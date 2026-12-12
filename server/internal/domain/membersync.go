package domain

import (
	"sort"

	"go.mongodb.org/mongo-driver/v2/bson"
)

type SyncAction string

const (
	SyncCreate SyncAction = "create"
	SyncUpdate SyncAction = "update"
	SyncDelete SyncAction = "delete"
)

// SyncChange is one membership mutation decided by PlanMembershipSync.
type SyncChange struct {
	Action     SyncAction
	TeamID     bson.ObjectID
	Membership *Membership // nil for SyncCreate
	OldSSO     Role
	NewSSO     Role
	// OldSubgroup and NewSubgroup are the SSO subgroup ids ("" for none).
	OldSubgroup string
	NewSubgroup string
}

// SSOGrant is the SSO state of one team membership: the role and the resolved subgroup id
// ("" for none).
type SSOGrant struct {
	Role       Role
	SubgroupID string
}

// PlanMembershipSync computes the membership changes that make every SSO role and SSO
// subgroup match `desired` (teamID → grant):
//   - existing memberships get ssoRole and ssoSubgroupId = desired or none;
//   - desired teams without a membership are created;
//   - memberships left with neither source are deleted.
//
// Manual roles are never touched. Unchanged memberships yield no change.
func PlanMembershipSync(existing []Membership, desired map[bson.ObjectID]SSOGrant) []SyncChange {
	var out []SyncChange
	seen := map[bson.ObjectID]bool{}
	for i := range existing {
		m := &existing[i]
		seen[m.TeamID] = true
		want := desired[m.TeamID]
		if m.SSORole == want.Role && m.SSOSubgroupID == want.SubgroupID {
			continue
		}
		c := SyncChange{TeamID: m.TeamID, Membership: m, OldSSO: m.SSORole, NewSSO: want.Role,
			OldSubgroup: m.SSOSubgroupID, NewSubgroup: want.SubgroupID}
		if want.Role == RoleNone && m.ManualRole == RoleNone {
			c.Action = SyncDelete
		} else {
			c.Action = SyncUpdate
		}
		out = append(out, c)
	}
	for team, g := range desired {
		if !seen[team] && g.Role != RoleNone {
			out = append(out, SyncChange{Action: SyncCreate, TeamID: team, NewSSO: g.Role, NewSubgroup: g.SubgroupID})
		}
	}
	// Deterministic order for stable audit output and tests.
	sort.Slice(out, func(i, j int) bool { return out[i].TeamID.Hex() < out[j].TeamID.Hex() })
	return out
}
