package service

import (
	"context"
	"errors"
	"os"
	"slices"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/team6083/procurement-hub/server/internal/audit"
	"github.com/team6083/procurement-hub/server/internal/auth"
	"github.com/team6083/procurement-hub/server/internal/authz"
	"github.com/team6083/procurement-hub/server/internal/domain"
	"github.com/team6083/procurement-hub/server/internal/mongotest"
	"github.com/team6083/procurement-hub/server/internal/store"
)

func TestMain(m *testing.M) { os.Exit(mongotest.Main(m)) }

// testStore returns a migrated throwaway database on the test replica set.
func testStore(t *testing.T) *store.Store {
	t.Helper()
	return mongotest.Store(t, "ph_test")
}

// syncClient is the client ID whose tokens run the membership sync in these tests.
const syncClient = "procurement-hub-web"

// A mapped group adds the membership automatically,
// removing the group removes it, and a manual membership survives.
func TestSSOSyncLifecycle(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	log := audit.New(st.DB)
	identity := NewIdentity(st, log, []string{syncClient})
	teams := NewTeams(st, log, "USD", []string{"USD"})

	if err := st.PutRoleMapping(ctx, domain.RoleMapping{
		ID: "m", Claim: domain.ClaimGroups, Pattern: "/teams/*/members", Team: "$1", Role: domain.RoleMember, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}

	admin, err := st.UpsertUser(ctx, "admin-sub", "root", "root@example.org", "Root")
	if err != nil {
		t.Fatal(err)
	}
	sys := authz.Actor{UserID: admin.ID, IsSystemAdmin: true}
	alpha, err := teams.Create(ctx, sys, CreateTeamInput{Slug: "alpha", Name: "Alpha", FirstAdminID: admin.ID})
	if err != nil {
		t.Fatal(err)
	}
	beta, err := teams.Create(ctx, sys, CreateTeamInput{Slug: "beta", Name: "Beta", FirstAdminID: admin.ID})
	if err != nil {
		t.Fatal(err)
	}

	p := &auth.Principal{Sub: "kai-sub", PreferredUsername: "kai", ClientID: syncClient, IssuedAt: time.Now().Add(-time.Hour), Groups: []string{"/teams/alpha/members"}}
	u, err := identity.Provision(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	role := func(team bson.ObjectID) domain.Role {
		m, err := st.GetMembership(ctx, team, u.ID)
		if err != nil {
			return domain.RoleNone
		}
		return m.Effective()
	}
	if role(alpha.ID) != domain.RoleMember {
		t.Fatal("mapped group should create membership")
	}

	// A manual membership in beta must survive SSO changes.
	if _, _, err := teams.AddMember(ctx, authz.Actor{UserID: admin.ID, IsSystemAdmin: true}, beta.ID, u.ID, domain.RoleMember); err != nil {
		t.Fatal(err)
	}

	// Newer token without the group: SSO membership is removed, manual stays.
	p2 := &auth.Principal{Sub: "kai-sub", PreferredUsername: "kai", ClientID: syncClient, IssuedAt: time.Now()}
	if _, err := identity.Provision(ctx, p2); err != nil {
		t.Fatal(err)
	}
	if role(alpha.ID) != domain.RoleNone {
		t.Error("membership should be removed when the group is gone")
	}
	if role(beta.ID) != domain.RoleMember {
		t.Error("manual membership must survive")
	}

	pg, err := log.PageForTeam(ctx, alpha.ID, bson.ObjectID{}, 50)
	if err != nil {
		t.Fatal(err)
	}
	var sawSync bool
	for _, e := range pg.Events {
		if e.Actor == "system:sso-sync" {
			sawSync = true
		}
	}
	if !sawSync {
		t.Error("expected audit events from system:sso-sync")
	}
}

// A newer token issued to another client, without the groups, leaves SSO
// memberships, batch assignments and lastSyncedTokenIat in place (#149).
func TestSSOSyncIgnoresOtherClients(t *testing.T) {
	e := newFlowEnv(t)
	ctx := context.Background()
	log := audit.New(e.st.DB)
	identity := NewIdentity(e.st, log, []string{syncClient})
	if err := e.st.PutRoleMapping(ctx, domain.RoleMapping{
		ID: "m", Claim: domain.ClaimGroups, Pattern: "/teams/*/members", Team: "$1", Role: domain.RoleMember, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}

	first := time.Now().Add(-time.Hour).Truncate(time.Second) // token iat has second precision
	u, err := identity.Provision(ctx, &auth.Principal{Sub: "sso-sub", PreferredUsername: "sso", ClientID: syncClient,
		IssuedAt: first, Groups: []string{"/teams/flow/members"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.GetMembership(ctx, e.team.ID, u.ID); err != nil {
		t.Fatalf("mapped group should create membership: %v", err)
	}
	b := e.openBatch(t)
	if _, err := e.batches.SetAssignments(ctx, e.admin, b.ID, b.Version, AssignmentsInput{
		Approvers: []bson.ObjectID{e.approver.UserID, u.ID},
	}); err != nil {
		t.Fatal(err)
	}

	// Another SPA's token: newer, no groups, issued to a client that is not listed.
	if _, err := identity.Provision(ctx, &auth.Principal{Sub: "sso-sub", PreferredUsername: "sso", ClientID: "other-spa",
		IssuedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.GetMembership(ctx, e.team.ID, u.ID); err != nil {
		t.Errorf("another client's token removed the SSO membership: %v", err)
	}
	got, err := e.st.GetBatch(ctx, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(got.Assignments.Approvers, u.ID) {
		t.Error("another client's token removed the batch assignment")
	}
	if fresh, err := e.st.GetUser(ctx, u.ID); err != nil {
		t.Fatal(err)
	} else if !fresh.LastSyncedTokenIat.Equal(first) {
		t.Errorf("lastSyncedTokenIat = %v, want %v", fresh.LastSyncedTokenIat, first)
	}
}

func TestTeamVersionConflictAndAdminCheck(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	log := audit.New(st.DB)
	teams := NewTeams(st, log, "USD", []string{"USD"})
	admin, _ := st.UpsertUser(ctx, "a", "a", "a@example.org", "A")
	other, _ := st.UpsertUser(ctx, "o", "o", "o@example.org", "O")
	sys := authz.Actor{UserID: admin.ID, IsSystemAdmin: true}
	tm, err := teams.Create(ctx, sys, CreateTeamInput{Slug: "gamma", Name: "Gamma", FirstAdminID: admin.ID})
	if err != nil {
		t.Fatal(err)
	}
	name := "Gamma 2"
	adminActor := authz.Actor{UserID: admin.ID, TeamRoles: map[bson.ObjectID]domain.Role{tm.ID: domain.RoleAdmin}}
	updated, err := teams.Update(ctx, adminActor, tm.ID, tm.Version, TeamPatch{Name: &name})
	if err != nil || updated.Version != tm.Version+1 {
		t.Fatalf("update: %v %+v", err, updated)
	}
	if _, err := teams.Update(ctx, adminActor, tm.ID, tm.Version, TeamPatch{Name: &name}); err == nil {
		t.Error("stale version must conflict")
	}
	outsider := authz.Actor{UserID: other.ID}
	n2 := "x"
	if _, err := teams.Update(ctx, outsider, tm.ID, updated.Version, TeamPatch{Name: &n2}); !errors.Is(err, ErrForbidden) {
		t.Errorf("non-admin update: %v", err)
	}
	if _, err := teams.Create(ctx, adminActor, CreateTeamInput{Slug: "x", Name: "X", FirstAdminID: admin.ID}); !errors.Is(err, ErrForbidden) {
		t.Errorf("non-sysadmin create: %v", err)
	}
}
