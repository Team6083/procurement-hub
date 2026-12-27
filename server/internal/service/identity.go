// Package service holds use cases orchestrating domain, store and audit.
package service

import (
	"container/list"
	"context"
	"log/slog"
	"sync"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/team6083/procurement-hub/server/internal/audit"
	"github.com/team6083/procurement-hub/server/internal/auth"
	"github.com/team6083/procurement-hub/server/internal/domain"
	"github.com/team6083/procurement-hub/server/internal/store"
)

// Identity provisions users just-in-time and syncs SSO memberships.
type Identity struct {
	st          *store.Store
	audit       *audit.Log
	cache       *iatCache
	syncClients map[string]bool
}

// NewIdentity returns the identity service. Only tokens issued to one of
// syncClients (MEMBERSHIP_SYNC_CLIENTS) run the membership sync.
func NewIdentity(st *store.Store, a *audit.Log, syncClients []string) *Identity {
	clients := make(map[string]bool, len(syncClients))
	for _, c := range syncClients {
		clients[c] = true
	}
	return &Identity{st: st, audit: a, cache: newIATCache(10000), syncClients: clients}
}

// Provision upserts the user for the principal and, if the token was issued to
// a sync client and is newer than the last synced one, runs the membership
// sync. It returns the user document.
//
// A token issued to another client (one that adds this API's audience) may
// lack the groups and roles the role mappings match, so it must not remove
// memberships: it leaves memberships, the role snapshot and
// lastSyncedTokenIat untouched. The name profile is refreshed from every
// client's tokens, since it only affects how the person is shown.
func (s *Identity) Provision(ctx context.Context, p *auth.Principal) (*domain.User, error) {
	u, err := s.st.UpsertUser(ctx, p.Sub, p.PreferredUsername, p.Email, p.Name)
	if err != nil {
		return nil, err
	}
	// A token without any name claim (no profile scope) says nothing about the name.
	if p.IssuedAt.After(u.ProfileTokenIat) && p.Profile != (domain.NameProfile{}) {
		if err := s.st.SetNameProfile(ctx, u.ID, p.IssuedAt, p.Profile); err != nil {
			return nil, err
		}
		u.Profile, u.ProfileTokenIat = &p.Profile, p.IssuedAt
		if p.Name != "" {
			u.DisplayName = p.Name
		}
	}
	if !s.syncClients[p.ClientID] {
		slog.Debug("membership sync skipped: token not issued to a sync client", "client", p.ClientID)
		return u, nil
	}
	// Fast path: in-process cache avoids reading lastSyncedTokenIat per request.
	last, ok := s.cache.get(p.Sub)
	if !ok {
		last = u.LastSyncedTokenIat
	}
	if !p.IssuedAt.After(last) {
		s.cache.put(p.Sub, last)
		return u, nil
	}
	if err := s.SyncMemberships(ctx, u, p); err != nil {
		return nil, err
	}
	if err := s.st.MarkSynced(ctx, u.ID, p.IssuedAt, p.PreferredUsername, p.Email, p.Name,
		domain.RoleSnapshot{Purchaser: p.IsPurchaser, Receiver: p.IsReceiver, At: time.Now().UTC()}); err != nil {
		return nil, err
	}
	s.cache.put(p.Sub, p.IssuedAt)
	u.Username, u.Email, u.DisplayName = p.PreferredUsername, p.Email, p.Name
	return u, nil
}

// SyncMemberships makes the user's SSO roles match the enabled role mappings.
func (s *Identity) SyncMemberships(ctx context.Context, u *domain.User, p *auth.Principal) error {
	rules, err := s.st.ListRoleMappings(ctx)
	if err != nil {
		return err
	}
	teams, err := s.st.ListTeams(ctx)
	if err != nil {
		return err
	}
	bySlug := make(map[string]*domain.Team, len(teams))
	for i := range teams {
		bySlug[teams[i].Slug] = &teams[i]
	}
	desired := map[bson.ObjectID]domain.SSOGrant{}
	for slug, d := range domain.DesiredSSO(rules, p.Groups, p.Roles) {
		t, ok := bySlug[slug]
		if !ok {
			slog.Debug("role mapping targets unknown team", "team", slug) // sync never creates teams
			continue
		}
		g := domain.SSOGrant{Role: d.Role}
		if d.SubgroupRule != "" {
			// Never creates a subgroup: an unknown or inactive one leaves the SSO subgroup unset.
			if g.SubgroupID = domain.ResolveSubgroup(t.Subgroups, d.SubgroupValue); g.SubgroupID == "" {
				slog.Warn("role mapping subgroup not found or inactive",
					"rule", d.SubgroupRule, "team", slug, "subgroup", d.SubgroupValue)
			}
		}
		desired[t.ID] = g
	}

	return s.st.WithTx(ctx, func(ctx context.Context) error {
		existing, err := s.st.MembershipsByUser(ctx, u.ID)
		if err != nil {
			return err
		}
		var events []domain.AuditEvent
		for _, ch := range domain.PlanMembershipSync(existing, desired) {
			switch ch.Action {
			case domain.SyncCreate:
				m := &domain.Membership{TeamID: ch.TeamID, UserID: u.ID, SSORole: ch.NewSSO, SSOSubgroupID: ch.NewSubgroup}
				if err := s.st.InsertMembership(ctx, m); err != nil {
					return err
				}
			case domain.SyncUpdate:
				if err := s.st.SetMembershipSSO(ctx, ch.Membership.ID, ch.NewSSO, ch.NewSubgroup); err != nil {
					return err
				}
			case domain.SyncDelete:
				if err := s.st.DeleteMembership(ctx, ch.Membership.ID); err != nil {
					return err
				}
				if err := removeAssignments(ctx, s.st, s.audit, audit.SystemActor("sso-sync"), ch.TeamID, u.ID); err != nil {
					return err
				}
			}
			var changes []domain.AuditChange
			if ch.OldSSO != ch.NewSSO {
				changes = append(changes, domain.AuditChange{Field: "ssoRole", From: roleOrNil(ch.OldSSO), To: roleOrNil(ch.NewSSO)})
			}
			if ch.OldSubgroup != ch.NewSubgroup {
				changes = append(changes, domain.AuditChange{Field: "ssoSubgroupId", From: idOrNil(ch.OldSubgroup), To: idOrNil(ch.NewSubgroup)})
			}
			events = append(events, domain.AuditEvent{
				Actor: audit.SystemActor("sso-sync"), TeamIDs: []bson.ObjectID{ch.TeamID},
				ObjectType: "membership", ObjectID: u.ID.Hex(), Action: "membership.sso_" + string(ch.Action),
				Changes: changes,
			})
		}
		return s.audit.Record(ctx, events...)
	})
}

// iatCache is a small LRU of sub → lastSyncedTokenIat. The database value
// remains authoritative; this only avoids redundant work.
type iatCache struct {
	mu  sync.Mutex
	cap int
	ll  *list.List
	m   map[string]*list.Element
}

type iatEntry struct {
	sub string
	iat time.Time
}

func newIATCache(capacity int) *iatCache {
	return &iatCache{cap: capacity, ll: list.New(), m: map[string]*list.Element{}}
}

func (c *iatCache) get(sub string) (time.Time, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.m[sub]; ok {
		c.ll.MoveToFront(e)
		return e.Value.(*iatEntry).iat, true
	}
	return time.Time{}, false
}

func (c *iatCache) put(sub string, iat time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.m[sub]; ok {
		en := e.Value.(*iatEntry)
		if iat.After(en.iat) {
			en.iat = iat
		}
		c.ll.MoveToFront(e)
		return
	}
	c.m[sub] = c.ll.PushFront(&iatEntry{sub, iat})
	if c.ll.Len() > c.cap {
		old := c.ll.Back()
		c.ll.Remove(old)
		delete(c.m, old.Value.(*iatEntry).sub)
	}
}
