package service

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/team6083/procurement-hub/server/internal/audit"
	"github.com/team6083/procurement-hub/server/internal/auth"
	"github.com/team6083/procurement-hub/server/internal/authz"
	"github.com/team6083/procurement-hub/server/internal/domain"
)

// The SSO sync resolves a rule's subgroup by name or alias (active subgroups only), never
// creates one, keeps the membership when it cannot resolve, lets the first rule with a subgroup
// win (file order, not id order) and audits ssoSubgroupId changes as system:sso-sync.
func TestSSOSyncSubgroup(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	log := audit.New(st.DB)
	identity := NewIdentity(st, log, []string{syncClient})
	teams := NewTeams(st, log, "USD", []string{"USD"})

	rules, err := ParseRuleFile([]byte(`rules:
  - {id: z-units, claim: groups, pattern: /teams/*/units/*, team: $1, role: member, subgroup: $2}
  - {id: a-members, claim: groups, pattern: /teams/*/members/*, team: $1, role: member, subgroup: $2}
`))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SyncManagedRoleMappings(ctx, rules); err != nil {
		t.Fatal(err)
	}

	admin, _ := st.UpsertUser(ctx, "admin-sub", "root", "root@example.org", "Root")
	sys := authz.Actor{UserID: admin.ID, IsSystemAdmin: true}
	tm, err := teams.Create(ctx, sys, CreateTeamInput{Slug: "alpha", Name: "Alpha", FirstAdminID: admin.ID})
	if err != nil {
		t.Fatal(err)
	}
	tm, err = teams.AddSubgroup(ctx, sys, tm.ID, tm.Version, "Hardware", []string{"HW"})
	if err != nil {
		t.Fatal(err)
	}
	tm, err = teams.AddSubgroup(ctx, sys, tm.ID, tm.Version, "Software", nil)
	if err != nil {
		t.Fatal(err)
	}
	tm, err = teams.AddSubgroup(ctx, sys, tm.ID, tm.Version, "Retired", nil)
	if err != nil {
		t.Fatal(err)
	}
	hw, sw, retired := tm.Subgroups[0].ID, tm.Subgroups[1].ID, tm.Subgroups[2].ID
	off := false
	if _, err := teams.UpdateSubgroup(ctx, sys, tm.ID, tm.Version, retired, nil, nil, &off); err != nil {
		t.Fatal(err)
	}

	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })

	n := 0
	sync := func(user string, groups ...string) (*domain.Membership, bool) {
		t.Helper()
		n++
		p := &auth.Principal{Sub: user + "-sub", PreferredUsername: user, ClientID: syncClient, IssuedAt: time.Now().Add(time.Duration(n) * time.Second), Groups: groups}
		u, err := identity.Provision(ctx, p)
		if err != nil {
			t.Fatal(err)
		}
		m, err := st.GetMembership(ctx, tm.ID, u.ID)
		if err != nil {
			return nil, false
		}
		return m, true
	}

	// From a name and from an alias, case-insensitively.
	if m, _ := sync("by-name", "/teams/alpha/members/software"); m == nil || m.SSOSubgroupID != sw {
		t.Errorf("by name: %+v", m)
	}
	m, _ := sync("by-alias", "/teams/alpha/members/hw")
	if m == nil || m.SSOSubgroupID != hw {
		t.Fatalf("by alias: %+v", m)
	}
	if logs.Len() != 0 {
		t.Errorf("unexpected log: %s", logs.String())
	}

	// Unknown and inactive subgroups: membership still created, SSO subgroup null, one warning each.
	for _, v := range []string{"nowhere", "retired"} {
		logs.Reset()
		m, ok := sync("u-"+v, "/teams/alpha/members/"+v)
		if !ok || m.SSORole != domain.RoleMember || m.SSOSubgroupID != "" {
			t.Errorf("%s: %+v", v, m)
		}
		if got := logs.String(); strings.Count(got, "level=WARN") != 1 || !strings.Contains(got, "rule=a-members") ||
			!strings.Contains(got, "team=alpha") || !strings.Contains(got, "subgroup="+v) {
			t.Errorf("%s: log = %q", v, got)
		}
	}
	if len(mustTeam(t, st, tm.ID).Subgroups) != 3 {
		t.Error("sync must not create subgroups")
	}

	// Two rules match: the first in file order wins even though its id sorts later.
	if m, _ := sync("both", "/teams/alpha/members/software", "/teams/alpha/units/HW"); m == nil || m.SSOSubgroupID != hw {
		t.Errorf("first rule should win: %+v", m)
	}
	// No matching rule has a subgroup: null.
	if err := st.PutRoleMapping(ctx, domain.RoleMapping{ID: "plain", Claim: domain.ClaimGroups, Pattern: "/teams/*/plain", Team: "$1", Role: domain.RoleMember, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if m, ok := sync("plain", "/teams/alpha/plain"); !ok || m.SSOSubgroupID != "" {
		t.Errorf("no subgroup rule: %+v", m)
	}

	// A later token with another group changes the subgroup and audits it; an unchanged one does not.
	if m, _ := sync("by-alias", "/teams/alpha/members/Software"); m.SSOSubgroupID != sw {
		t.Errorf("changed: %+v", m)
	}
	before := mustMembership(t, st, tm.ID, "by-alias-sub").Version
	sync("by-alias", "/teams/alpha/members/Software")
	if after := mustMembership(t, st, tm.ID, "by-alias-sub").Version; after != before {
		t.Errorf("unchanged sync bumped version %d -> %d", before, after)
	}
	pg, err := log.PageForTeam(ctx, tm.ID, bson.ObjectID{}, 100)
	if err != nil {
		t.Fatal(err)
	}
	var changes []domain.AuditChange
	for _, e := range pg.Events {
		if e.Actor != "system:sso-sync" || e.Action != "membership.sso_update" {
			continue
		}
		for _, c := range e.Changes {
			if c.Field == "ssoSubgroupId" {
				changes = append(changes, c)
			}
		}
	}
	if len(changes) != 1 || changes[0].From != hw || changes[0].To != sw {
		t.Errorf("ssoSubgroupId audit = %+v", changes)
	}
}

func mustTeam(t *testing.T, st interface {
	GetTeam(context.Context, bson.ObjectID) (*domain.Team, error)
}, id bson.ObjectID) *domain.Team {
	t.Helper()
	tm, err := st.GetTeam(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return tm
}

func mustMembership(t *testing.T, st interface {
	GetMembership(context.Context, bson.ObjectID, bson.ObjectID) (*domain.Membership, error)
	UpsertUser(context.Context, string, string, string, string) (*domain.User, error)
}, teamID bson.ObjectID, sub string) *domain.Membership {
	t.Helper()
	u, err := st.UpsertUser(context.Background(), sub, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	m, err := st.GetMembership(context.Background(), teamID, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	return m
}
