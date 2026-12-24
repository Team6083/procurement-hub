package service

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/shopspring/decimal"
	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/team6083/procurement-hub/server/internal/audit"
	"github.com/team6083/procurement-hub/server/internal/authz"
	"github.com/team6083/procurement-hub/server/internal/domain"
	"github.com/team6083/procurement-hub/server/internal/store"
)

const (
	JobBatchClose            = "batch.close"
	JobBatchDeadlineReminder = "batch.deadline_reminder"
)

func closeJobKey(id bson.ObjectID) string    { return JobBatchClose + ":" + id.Hex() }
func reminderJobKey(id bson.ObjectID) string { return JobBatchDeadlineReminder + ":" + id.Hex() }

type Batches struct {
	st        *store.Store
	audit     *audit.Log
	supported []string
	cur       domain.Currencies
	now       func() time.Time
}

func NewBatches(st *store.Store, a *audit.Log, supportedCurrencies []string, cur domain.Currencies) *Batches {
	return &Batches{st: st, audit: a, supported: supportedCurrencies, cur: cur, now: func() time.Time { return time.Now().UTC() }}
}

// batchCtx loads a batch with its team and enforces read visibility.
func (s *Batches) load(ctx context.Context, actor authz.Actor, id bson.ObjectID) (*domain.Batch, *domain.Team, error) {
	b, err := s.st.GetBatch(ctx, id)
	if err != nil {
		return nil, nil, mapStore(err)
	}
	t, err := s.st.GetTeam(ctx, b.TeamID)
	if err != nil {
		return nil, nil, mapStore(err)
	}
	if !canReadBatchRecord(actor, t, b) {
		// Do not reveal existence of invisible batches.
		return nil, nil, ErrNotFound
	}
	return b, t, nil
}

// canReadBatchRecord is CanReadBatch plus the proposal draft rule: only the proposer and
// system admins (read-only) see a proposal_draft batch, whatever the team's visibility.
func canReadBatchRecord(actor authz.Actor, t *domain.Team, b *domain.Batch) bool {
	if b.Status == domain.BatchProposalDraft {
		return actor.IsSystemAdmin || b.CreatedBy == actor.UserID
	}
	return actor.CanReadBatch(t.ID, t.Visibility, b.VisibilityOverride)
}

// proposalDraftReadOnly is true for a proposal_draft batch the actor may read but not change
// (a system admin): only the proposer writes to a draft.
func proposalDraftReadOnly(actor authz.Actor, b *domain.Batch) bool {
	return b.Status == domain.BatchProposalDraft && b.CreatedBy != actor.UserID
}

// loadRestrictable is load plus the purchaser/receiver exception:
// a review-confirmed batch they cannot otherwise read is readable in the
// restricted view (restricted = true). Not confirmed: 404.
func (s *Batches) loadRestrictable(ctx context.Context, actor authz.Actor, id bson.ObjectID) (b *domain.Batch, t *domain.Team, restricted bool, err error) {
	b, err = s.st.GetBatch(ctx, id)
	if err != nil {
		return nil, nil, false, mapStore(err)
	}
	t, err = s.st.GetTeam(ctx, b.TeamID)
	if err != nil {
		return nil, nil, false, mapStore(err)
	}
	if canReadBatchRecord(actor, t, b) {
		return b, t, false, nil
	}
	if (actor.IsPurchaser || actor.IsReceiver) && b.ReviewConfirmation != nil {
		return b, t, true, nil
	}
	return nil, nil, false, ErrNotFound
}

func (s *Batches) Get(ctx context.Context, actor authz.Actor, id bson.ObjectID) (*domain.Batch, *domain.Team, error) {
	b, t, _, err := s.loadRestrictable(ctx, actor, id)
	if err != nil {
		return nil, nil, err
	}
	if err := s.hydrateCost(ctx, b); err != nil {
		return nil, nil, err
	}
	return b, t, nil
}

// hydrateCost fills the computed batch cost: the sum of the
// costs of its items that have placed lines; null (costIncomplete) when any is
// not computable, and null without incomplete when nothing is placed.
func (s *Batches) hydrateCost(ctx context.Context, b *domain.Batch) error {
	if b == nil || b.ReviewConfirmation == nil {
		return nil
	}
	items, err := s.st.ItemsByBatchStatus(ctx, b.ID, domain.ItemApproved)
	if err != nil {
		return err
	}
	var sums []domain.CostSum
	for _, it := range items {
		if it.OrderedQuantity <= 0 {
			sums = append(sums, domain.CostSum{})
			continue
		}
		var v *decimal.Decimal
		if it.CostBase != nil {
			d := it.CostBase.Decimal
			v = &d
		}
		sums = append(sums, domain.SumPlaced([]*decimal.Decimal{v}))
	}
	c := domain.BatchCost(sums)
	b.CostIncomplete = c.Incomplete
	if c.Value != nil {
		b.CostBase = &domain.Decimal{Decimal: *c.Value}
	}
	return nil
}

type CreateBatchInput struct {
	Title       string
	Description string
	Propose     bool
}

// Create makes a draft batch (team admin, propose=false) or a proposal draft (any member).
func (s *Batches) Create(ctx context.Context, actor authz.Actor, teamID bson.ObjectID, in CreateBatchInput) (*domain.Batch, error) {
	var b *domain.Batch
	err := s.st.WithTx(ctx, func(ctx context.Context) (err error) {
		b, err = s.create(ctx, actor, teamID, in)
		return err
	})
	if err != nil {
		return nil, err
	}
	return b, nil
}

// create is Create in the caller's transaction.
func (s *Batches) create(ctx context.Context, actor authz.Actor, teamID bson.ObjectID, in CreateBatchInput) (*domain.Batch, error) {
	t, err := visibleTeam(ctx, s.st, actor, teamID)
	if err != nil {
		return nil, err
	}
	if t.Archived {
		return nil, Rule("team_archived", "Archived teams are read-only.")
	}
	title := strings.TrimSpace(in.Title)
	if title == "" || len([]rune(title)) > 200 {
		return nil, InvalidText("title", title, 200)
	}
	b := &domain.Batch{TeamID: teamID, Title: title, Description: in.Description, CreatedBy: actor.UserID}
	switch {
	case actor.CanAdminTeam(teamID) && !in.Propose:
		b.Status, b.Origin = domain.BatchDraft, "created"
	case actor.IsMember(teamID):
		b.Status, b.Origin = domain.BatchProposalDraft, "proposed" // submitted later with SubmitProposal
	default:
		return nil, ErrForbidden
	}
	if b.Status != domain.BatchProposalDraft { // a draft is numbered when it is submitted
		n, err := s.st.NextBatchNumber(ctx, teamID)
		if err != nil {
			return nil, mapStore(err)
		}
		b.Number = &n
	}
	if err := s.st.InsertBatch(ctx, b); err != nil {
		return nil, err
	}
	if err := s.audit.Record(ctx, s.event(actor.UserID.Hex(), b, "batch.created", domain.AuditChange{Field: "status", From: "", To: string(b.Status)})); err != nil {
		return nil, err
	}
	return b, nil
}

// batchNumber is the batch's number for displays that only see numbered batches (0 without one).
func batchNumber(b *domain.Batch) int {
	if b.Number == nil {
		return 0
	}
	return *b.Number
}

func (s *Batches) event(actor string, b *domain.Batch, action string, changes ...domain.AuditChange) domain.AuditEvent {
	return domain.AuditEvent{
		Actor: actor, TeamIDs: []bson.ObjectID{b.TeamID}, BatchID: b.ID, ObjectType: "batch", ObjectID: b.ID.Hex(),
		Action: action, Changes: changes,
	}
}

// ---- list ----

type ListBatchesInput struct {
	TeamID bson.ObjectID
	Status domain.BatchStatus
	Query  string
	Cursor bson.ObjectID
	Limit  int
}

type BatchPage struct {
	Items      []domain.Batch
	NextCursor *bson.ObjectID
}

// List returns visible batches newest-first with cursor pagination. Visibility
// depends on the team (and per-batch override), so it is filtered after
// fetching; the scan continues until the page is full or data runs out.
func (s *Batches) List(ctx context.Context, actor authz.Actor, in ListBatchesInput) (*BatchPage, error) {
	limit := in.Limit
	if limit < 1 {
		limit = 50
	}
	if limit > 100 {
		limit = 100
	}
	teams := map[bson.ObjectID]*domain.Team{}
	teamVis := func(id bson.ObjectID) (*domain.Team, error) {
		if t, ok := teams[id]; ok {
			return t, nil
		}
		t, err := s.st.GetTeam(ctx, id)
		if err != nil {
			return nil, err
		}
		teams[id] = t
		return t, nil
	}
	f := store.BatchFilter{TeamID: in.TeamID, Status: in.Status, Query: strings.TrimSpace(in.Query), After: in.Cursor}
	page := &BatchPage{Items: []domain.Batch{}}
	// A filter on a team the actor cannot see behaves like one on an unknown team: an empty page,
	// even when that team has public batches, so the filter does not reveal that the team exists.
	if !in.TeamID.IsZero() {
		t, err := teamVis(in.TeamID)
		if errors.Is(err, store.ErrNotFound) {
			return page, nil
		}
		if err != nil {
			return nil, mapStore(err)
		}
		if !actor.CanSeeTeam(t.ID, t.Visibility) {
			return page, nil
		}
	}
	for {
		rows, err := s.st.ListBatches(ctx, f, int64(limit)*2)
		if err != nil {
			return nil, err
		}
		for _, b := range rows {
			t, err := teamVis(b.TeamID)
			if err != nil {
				return nil, mapStore(err)
			}
			if !canReadBatchRecord(actor, t, &b) {
				continue
			}
			if len(page.Items) == limit {
				last := page.Items[len(page.Items)-1].ID
				page.NextCursor = &last
				return page, nil
			}
			page.Items = append(page.Items, b)
		}
		if len(rows) < limit*2 {
			return page, nil
		}
		f.After = rows[len(rows)-1].ID
	}
}

// ---- update ----

type BatchPatch struct {
	Title              *string
	Description        *string
	DeadlineSet        bool
	Deadline           *time.Time
	VisibilitySet      bool
	VisibilityOverride domain.Visibility // "" clears
}

func isClosedStatus(s domain.BatchStatus) bool {
	return s == domain.BatchCompleted || s == domain.BatchCancelled || s == domain.BatchProposalRejected
}

func (s *Batches) Update(ctx context.Context, actor authz.Actor, id bson.ObjectID, version int64, p BatchPatch) (*domain.Batch, error) {
	b, t, err := s.load(ctx, actor, id)
	if err != nil {
		return nil, err
	}
	if b.Status == domain.BatchProposalDraft {
		// The proposer edits the details of their draft; deadline and visibility belong to the team's admins.
		if b.CreatedBy != actor.UserID || p.DeadlineSet || p.VisibilitySet {
			return nil, ErrForbidden
		}
	} else if !actor.CanAdminTeam(t.ID) {
		return nil, ErrForbidden
	}
	if t.Archived {
		return nil, Rule("team_archived", "Archived teams are read-only.")
	}
	if isClosedStatus(b.Status) {
		return nil, Rule("batch_closed", "This batch can no longer be edited.")
	}
	var set bson.D
	var changes []domain.AuditChange
	chg := func(f string, from, to any) {
		set = append(set, bson.E{Key: f, Value: to})
		changes = append(changes, domain.AuditChange{Field: f, From: from, To: to})
	}
	if p.Title != nil && strings.TrimSpace(*p.Title) != b.Title {
		n := strings.TrimSpace(*p.Title)
		if n == "" || len([]rune(n)) > 200 {
			return nil, InvalidText("title", n, 200)
		}
		chg("title", b.Title, n)
	}
	if p.Description != nil && *p.Description != b.Description {
		chg("description", b.Description, *p.Description)
	}
	deadlineChanged := false
	if p.DeadlineSet && !sameTime(p.Deadline, b.Deadline) {
		if b.Status == domain.BatchCollecting && (p.Deadline == nil || !p.Deadline.After(s.now())) {
			return nil, Rule(domain.ErrDeadlinePast.Error(), "The deadline must be in the future while collecting.")
		}
		chg("deadline", b.Deadline, p.Deadline)
		deadlineChanged = true
	}
	if p.VisibilitySet && p.VisibilityOverride != b.VisibilityOverride {
		if p.VisibilityOverride != "" && !p.VisibilityOverride.Valid() {
			return nil, Invalid("visibilityOverride", "must be null, public or members")
		}
		chg("visibilityOverride", b.VisibilityOverride, p.VisibilityOverride)
	}
	if len(set) == 0 {
		if b.Version != version {
			return nil, ErrVersionConflict
		}
		return b, nil
	}
	var out *domain.Batch
	err = s.st.WithTx(ctx, func(ctx context.Context) error {
		nb, err := s.st.UpdateBatch(ctx, b.ID, version, set)
		if err != nil {
			return mapStore(err)
		}
		out = nb
		if deadlineChanged && nb.Status == domain.BatchCollecting {
			if err := s.scheduleDeadlineJobs(ctx, nb); err != nil {
				return err
			}
		}
		return s.audit.Record(ctx, s.event(actor.UserID.Hex(), nb, "batch.updated", changes...))
	})
	if err == nil {
		err = s.hydrateCost(ctx, out)
	}
	return out, err
}

func sameTime(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Equal(*b)
}

// ---- assignments ----

type AssignmentsInput struct {
	Approvers, Purchasers []bson.ObjectID
}

func dedupe(ids []bson.ObjectID) []bson.ObjectID {
	seen := map[bson.ObjectID]bool{}
	out := []bson.ObjectID{}
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// sameIDSet reports whether two duplicate-free id lists hold the same ids.
func sameIDSet(a, b []bson.ObjectID) bool {
	if len(a) != len(b) {
		return false
	}
	for _, id := range a {
		if !slices.Contains(b, id) {
			return false
		}
	}
	return true
}

// SetAssignments replaces the batch's approvers and purchasers. Approvers must
// be team members; purchasers must have the role in users.roleSnapshot and
// grant nothing.
func (s *Batches) SetAssignments(ctx context.Context, actor authz.Actor, id bson.ObjectID, version int64, in AssignmentsInput) (*domain.Batch, error) {
	b, t, err := s.load(ctx, actor, id)
	if err != nil {
		return nil, err
	}
	if !actor.CanAdminTeam(t.ID) || b.Status == domain.BatchProposalDraft {
		return nil, ErrForbidden
	}
	if t.Archived {
		return nil, Rule("team_archived", "Archived teams are read-only.")
	}
	if isClosedStatus(b.Status) {
		return nil, Rule("batch_closed", "This batch can no longer be edited.")
	}
	next := domain.Assignments{Approvers: dedupe(in.Approvers), Purchasers: dedupe(in.Purchasers)}
	members, err := s.st.MembershipsByTeam(ctx, t.ID)
	if err != nil {
		return nil, err
	}
	isMember := map[bson.ObjectID]bool{}
	for _, m := range members {
		isMember[m.UserID] = true
	}
	for _, uid := range next.Approvers {
		if !isMember[uid] {
			return nil, Invalid("approvers", uid.Hex()+" is not a member of this team")
		}
	}
	for _, uid := range next.Purchasers {
		u, err := s.st.GetUser(ctx, uid)
		if err != nil || !u.RoleSnapshot.Purchaser {
			return nil, Invalid("purchasers", uid.Hex()+" is not a purchaser")
		}
	}
	// Approvers and purchasers are sets: a reordered list is no change.
	if sameIDSet(b.Assignments.Approvers, next.Approvers) && sameIDSet(b.Assignments.Purchasers, next.Purchasers) {
		if b.Version != version {
			return nil, ErrVersionConflict
		}
		return b, s.hydrateCost(ctx, b)
	}
	var out *domain.Batch
	err = s.st.WithTx(ctx, func(ctx context.Context) error {
		nb, err := s.st.UpdateBatch(ctx, b.ID, version, bson.D{{Key: "assignments", Value: next}})
		if err != nil {
			return mapStore(err)
		}
		out = nb
		added := func(old, now []bson.ObjectID) []bson.ObjectID {
			var r []bson.ObjectID
			for _, id := range now {
				if !slices.Contains(old, id) {
					r = append(r, id)
				}
			}
			return r
		}
		for _, uid := range append(added(b.Assignments.Approvers, next.Approvers), added(b.Assignments.Purchasers, next.Purchasers)...) {
			if err := s.st.Emit(ctx, store.EventRecord{Type: "assignment.added", Actor: actor.UserID.Hex(), TeamID: nb.TeamID, BatchID: nb.ID, ObjectID: nb.ID.Hex(), Recipient: uid.Hex()}); err != nil {
				return err
			}
		}
		return s.audit.Record(ctx, s.event(actor.UserID.Hex(), nb, "batch.assignments_changed",
			domain.AuditChange{Field: "assignments", From: b.Assignments, To: next}))
	})
	if err == nil {
		err = s.hydrateCost(ctx, out)
	}
	return out, err
}

// ---- transitions ----

type TransitionInput struct {
	Action          domain.BatchAction
	Reason          string
	Deadline        *time.Time
	PurchaseOutside bool
}

// Transition performs a manual lifecycle action.
func (s *Batches) Transition(ctx context.Context, actor authz.Actor, id bson.ObjectID, version int64, in TransitionInput) (*domain.Batch, error) {
	b, t, err := s.load(ctx, actor, id)
	if err != nil {
		return nil, err
	}
	if t.Archived {
		return nil, Rule("team_archived", "Archived teams are read-only.")
	}
	isProposer := b.CreatedBy == actor.UserID && b.Origin == "proposed"
	switch in.Action {
	case domain.ActSubmitProposal:
		return nil, Rule("invalid_transition", "Submit a proposal draft with the submit_proposal endpoint.")
	case domain.ActWithdrawProposal:
		if !isProposer {
			return nil, ErrForbidden
		}
	case domain.ActRestoreProposal:
		// A withdrawn proposal may also be restored by its proposer.
		if !actor.CanAdminTeam(t.ID) && (!isProposer || b.Status != domain.BatchCancelled) {
			return nil, ErrForbidden
		}
	case domain.ActConfirmReview, domain.ActUnconfirmReview:
		if !actor.CanConfirmReview(t.ID, authzAssignments(b.Assignments)) {
			return nil, ErrForbidden
		}
	default:
		if !actor.CanAdminTeam(t.ID) {
			return nil, ErrForbidden
		}
	}
	return s.transition(ctx, actor.UserID.Hex(), b, version, in, isProposer)
}

// SubmitProposal turns the caller's proposal draft into a proposal: at least one item is
// required, and admins are notified (batch.proposed) only now.
func (s *Batches) SubmitProposal(ctx context.Context, actor authz.Actor, id bson.ObjectID, version int64) (*domain.Batch, error) {
	b, t, err := s.load(ctx, actor, id)
	if err != nil {
		return nil, err
	}
	if b.CreatedBy != actor.UserID || b.Origin != "proposed" {
		return nil, ErrForbidden
	}
	if t.Archived {
		return nil, Rule("team_archived", "Archived teams are read-only.")
	}
	return s.transition(ctx, actor.UserID.Hex(), b, version, TransitionInput{Action: domain.ActSubmitProposal}, true)
}

// DeleteProposalDraft hard-deletes the caller's proposal draft and its items. The audit event keeps
// the removed content; the batch number and item numbers are not reused.
func (s *Batches) DeleteProposalDraft(ctx context.Context, actor authz.Actor, id bson.ObjectID, version int64) error {
	b, t, err := s.load(ctx, actor, id)
	if err != nil {
		return err
	}
	if b.CreatedBy != actor.UserID || b.Origin != "proposed" {
		return ErrForbidden
	}
	if t.Archived {
		return Rule("team_archived", "Archived teams are read-only.")
	}
	if b.Status != domain.BatchProposalDraft {
		return Rule("invalid_transition", "Only a proposal draft can be deleted.")
	}
	return s.st.WithTx(ctx, func(ctx context.Context) error {
		cur, err := s.st.GetBatch(ctx, b.ID)
		if err != nil {
			return mapStore(err)
		}
		if cur.Status != domain.BatchProposalDraft {
			return Rule("invalid_transition", "Only a proposal draft can be deleted.")
		}
		items, err := s.st.ListItems(ctx, b.ID)
		if err != nil {
			return err
		}
		if err := s.st.DeleteBatch(ctx, b.ID, version); err != nil {
			return mapStore(err)
		}
		if err := s.st.DeleteItemsOfBatch(ctx, b.ID); err != nil {
			return err
		}
		return s.audit.Record(ctx, s.event(actor.UserID.Hex(), cur, "batch.deleted",
			domain.AuditChange{Field: "batch", From: struct {
				Batch *domain.Batch `json:"batch"`
				Items []domain.Item `json:"items"`
			}{cur, items}, To: nil}))
	})
}

// transition is the permission-free core, also used by the deadline job.
func (s *Batches) transition(ctx context.Context, actorLabel string, b *domain.Batch, version int64, in TransitionInput, isProposer bool) (*domain.Batch, error) {
	var out *domain.Batch
	err := s.st.WithTx(ctx, func(ctx context.Context) error {
		cur, err := s.st.GetBatch(ctx, b.ID)
		if err != nil {
			return mapStore(err)
		}
		b = cur
		counts, err := s.st.ItemCounts(ctx, b.ID)
		if err != nil {
			return err
		}
		deadline := in.Deadline
		if (in.Action == domain.ActOpen || in.Action == domain.ActUncancel) && deadline == nil {
			deadline = b.Deadline // uncancel only needs a new one when this has passed
		}
		res, err := domain.ApplyAction(b.Status, domain.ActionInput{
			Action: in.Action, Now: s.now(), Deadline: deadline, Assignments: b.Assignments,
			Reason: strings.TrimSpace(in.Reason), Items: counts, ActorIsProposer: isProposer,
			StatusBeforeCancel: b.StatusBeforeCancel,
		})
		if err != nil {
			return ruleFromDomain(err)
		}
		to := res.To
		var confirmation *domain.ReviewConfirmation
		var blockers []Blocker
		switch in.Action {
		case domain.ActConfirmReview:
			by, _ := bson.ObjectIDFromHex(actorLabel)
			confirmation = &domain.ReviewConfirmation{By: by, At: s.now(), PurchaseOutside: in.PurchaseOutside}
		case domain.ActUnconfirmReview:
			if blockers, err = s.unconfirmBlockers(ctx, b); err != nil {
				return err
			}
			if len(blockers) > 0 {
				return &BlockedError{Blockers: blockers}
			}
		}
		set := bson.D{
			{Key: "status", Value: to}, {Key: "statusReason", Value: res.Reason},
			{Key: "statusChangedAt", Value: s.now()},
			{Key: "statusBeforeCancel", Value: res.StatusBeforeCancel},
		}
		changes := []domain.AuditChange{{Field: "status", From: string(b.Status), To: string(to)}}
		if res.SetDeadline && deadline != nil && !sameTime(deadline, b.Deadline) {
			set = append(set, bson.E{Key: "deadline", Value: *deadline})
			changes = append(changes, domain.AuditChange{Field: "deadline", From: b.Deadline, To: *deadline})
		}
		if in.Action == domain.ActOpen && deadline != nil && b.Deadline == nil {
			set = append(set, bson.E{Key: "deadline", Value: *deadline})
		}
		if in.Action == domain.ActSubmitProposal {
			n, err := s.st.NextBatchNumber(ctx, b.TeamID) // numbered on submit, in this transaction
			if err != nil {
				return mapStore(err)
			}
			set = append(set, bson.E{Key: "number", Value: n})
			changes = append(changes, domain.AuditChange{Field: "number", From: nil, To: n})
		}
		switch in.Action {
		case domain.ActConfirmReview:
			set = append(set, bson.E{Key: "reviewConfirmation", Value: confirmation})
		case domain.ActUnconfirmReview:
			set = append(set, bson.E{Key: "reviewConfirmation", Value: nil})
		}
		nb, err := s.st.UpdateBatch(ctx, b.ID, version, set)
		if err != nil {
			return mapStore(err)
		}
		// Jobs follow the collecting state.
		switch {
		case res.To == domain.BatchCollecting:
			if err := s.scheduleDeadlineJobs(ctx, nb); err != nil {
				return err
			}
		case b.Status == domain.BatchCollecting:
			if err := s.cancelDeadlineJobs(ctx, nb.ID); err != nil {
				return err
			}
		}
		evs := []domain.AuditEvent{s.event(actorLabel, nb, "batch."+string(in.Action), changes...)}
		if res.Reason != "" {
			evs[0].Comment = res.Reason
		} else if in.Reason != "" {
			evs[0].Comment = strings.TrimSpace(in.Reason)
		}
		switch in.Action {
		case domain.ActConfirmReview:
			if err := s.afterConfirm(ctx, nb, &evs); err != nil {
				return err
			}
			if nb, err = s.st.GetBatch(ctx, nb.ID); err != nil {
				return err
			}
		case domain.ActUnconfirmReview:
			if err := s.afterUnconfirm(ctx, nb, actorLabel, &evs); err != nil {
				return err
			}
		}
		if err := s.emitBatchEvent(ctx, actorLabel, b, nb, in.Action); err != nil {
			return err
		}
		out = nb
		return s.audit.Record(ctx, evs...)
	})
	if err == nil {
		err = s.hydrateCost(ctx, out)
	}
	return out, err
}

// emitBatchEvent writes the notification event for a manual transition
// using the notification event names; undo actions emit "<event>.undone" (the store
// appends the suffix). Transitions with no catalog event emit nothing.
// Nothing sends it yet.
func (s *Batches) emitBatchEvent(ctx context.Context, actor string, pre, b *domain.Batch, a domain.BatchAction) error {
	typ, undone := "", false
	switch a {
	case domain.ActOpen, domain.ActReopen:
		typ = "batch.opened"
	case domain.ActStartReview:
		typ = "batch.review_started"
	case domain.ActClose:
		typ = "batch.review_started"
		if b.Status == domain.BatchCancelled { // no items left: automatic cancel
			typ = "batch.cancelled"
		}
	case domain.ActCancel:
		typ = "batch.cancelled"
	case domain.ActUncancel:
		typ, undone = "batch.cancelled", true
	case domain.ActSubmitProposal:
		typ = "batch.proposed"
	case domain.ActRejectProposal:
		typ = "batch.proposal_rejected"
	case domain.ActRestoreProposal:
		if pre.Status == domain.BatchProposalRejected {
			typ, undone = "batch.proposal_rejected", true
		}
	case domain.ActConfirmReview:
		typ = "batch.review_confirmed"
	case domain.ActUnconfirmReview:
		typ, undone = "batch.review_confirmed", true
	}
	if typ == "" {
		return nil
	}
	return s.st.Emit(ctx, store.EventRecord{Type: typ, Actor: actor, TeamID: b.TeamID, BatchID: b.ID, ObjectID: b.ID.Hex(), Undone: undone})
}

// DeriveStatus re-derives the status of a review-confirmed batch from the
// fulfillment of its approved items inside the caller's
// transaction. Automatic changes are audited as system:derive and bump the
// batch version.
func (s *Batches) DeriveStatus(ctx context.Context, batchID bson.ObjectID) error {
	b, err := s.st.GetBatch(ctx, batchID)
	if err != nil {
		return mapStore(err)
	}
	if b.ReviewConfirmation == nil {
		return nil
	}
	items, err := s.st.ItemsByBatchStatus(ctx, b.ID, domain.ItemApproved)
	if err != nil {
		return err
	}
	var fs []domain.Fulfillment
	for _, it := range items {
		if it.Fulfillment != nil {
			fs = append(fs, *it.Fulfillment)
		}
	}
	to := domain.DeriveBatchStatus(fs)
	if to == b.Status {
		return nil
	}
	nb, err := s.st.UpdateBatch(ctx, b.ID, b.Version, bson.D{
		{Key: "status", Value: to}, {Key: "statusChangedAt", Value: s.now()}, {Key: "statusReason", Value: ""},
	})
	if err != nil {
		return mapStore(err)
	}
	if to == domain.BatchCompleted {
		if err := s.st.Emit(ctx, store.EventRecord{Type: "batch.completed", Actor: audit.SystemActor("derive"), TeamID: nb.TeamID, BatchID: nb.ID, ObjectID: nb.ID.Hex()}); err != nil {
			return err
		}
	}
	return s.audit.Record(ctx, s.event(audit.SystemActor("derive"), nb, "batch.status_derived",
		domain.AuditChange{Field: "status", From: string(b.Status), To: string(to)}))
}

// unconfirmBlockers: items linked to placed lines or marked unpurchasable.
func (s *Batches) unconfirmBlockers(ctx context.Context, b *domain.Batch) ([]Blocker, error) {
	items, err := s.st.ItemsByBatchStatus(ctx, b.ID, domain.ItemApproved)
	if err != nil {
		return nil, err
	}
	var out []Blocker
	for _, it := range items {
		if it.Unpurchasable != nil {
			out = append(out, Blocker{Type: "item", ID: it.ID.Hex(), Label: "#" + itoa(it.SeqNo) + " " + it.Name + " (unpurchasable)"})
		}
		if it.External != nil {
			out = append(out, Blocker{Type: "item", ID: it.ID.Hex(), Label: "#" + itoa(it.SeqNo) + " " + it.Name + " (handled outside)"})
		}
		placed, err := s.placedLinesOf(ctx, it.ID)
		if err != nil {
			return nil, err
		}
		out = append(out, placed...)
	}
	return out, nil
}

// afterConfirm initialises the computed purchasing fields of the approved
// items and derives the batch status.
func (s *Batches) afterConfirm(ctx context.Context, b *domain.Batch, evs *[]domain.AuditEvent) error {
	items, err := s.st.ItemsByBatchStatus(ctx, b.ID, domain.ItemApproved)
	if err != nil {
		return err
	}
	for _, it := range items {
		if err := s.refreshItem(ctx, b, &it); err != nil {
			return err
		}
	}
	return s.DeriveStatus(ctx, b.ID)
}

// afterUnconfirm clears computed fields and removes draft lines of the
// batch's items (their content is written to audit).
func (s *Batches) afterUnconfirm(ctx context.Context, b *domain.Batch, actor string, evs *[]domain.AuditEvent) error {
	items, err := s.st.ItemsByBatchStatus(ctx, b.ID, domain.ItemApproved)
	if err != nil {
		return err
	}
	for _, it := range items {
		removed, err := s.removeDraftLinesOf(ctx, b, &it, actor)
		if err != nil {
			return err
		}
		*evs = append(*evs, removed...)
		if _, err := s.st.UpdateItem(ctx, it.ID, it.Version, bson.D{
			{Key: "fulfillment", Value: nil}, {Key: "plannedQuantity", Value: 0}, {Key: "toPurchaseQuantity", Value: 0},
			{Key: "orderedQuantity", Value: 0}, {Key: "receivedQuantity", Value: 0}, {Key: "costBase", Value: nil},
		}); err != nil {
			return mapStore(err)
		}
	}
	return nil
}

// ---- deadline jobs ----

func (s *Batches) scheduleDeadlineJobs(ctx context.Context, b *domain.Batch) error {
	if b.Deadline == nil {
		return nil
	}
	payload := bson.M{"batchId": b.ID}
	if err := s.st.UpsertJob(ctx, closeJobKey(b.ID), JobBatchClose, *b.Deadline, payload); err != nil {
		return err
	}
	if remind := b.Deadline.Add(-24 * time.Hour); remind.After(s.now()) {
		return s.st.UpsertJob(ctx, reminderJobKey(b.ID), JobBatchDeadlineReminder, remind, payload)
	}
	return s.st.DeleteJob(ctx, reminderJobKey(b.ID))
}

func (s *Batches) cancelDeadlineJobs(ctx context.Context, id bson.ObjectID) error {
	if err := s.st.DeleteJob(ctx, closeJobKey(id)); err != nil {
		return err
	}
	return s.st.DeleteJob(ctx, reminderJobKey(id))
}

// CloseDue is the batch.close job: it closes collection once the deadline has
// passed. It is idempotent and a no-op if the batch has moved on or the
// deadline was extended since the job was scheduled.
func (s *Batches) CloseDue(ctx context.Context, batchID bson.ObjectID) error {
	b, err := s.st.GetBatch(ctx, batchID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		return err
	}
	if b.Status != domain.BatchCollecting || b.Deadline == nil || b.Deadline.After(s.now()) {
		return nil
	}
	_, err = s.transition(ctx, audit.SystemActor("batch.close"), b, b.Version, TransitionInput{Action: domain.ActClose}, false)
	if errors.Is(err, ErrVersionConflict) {
		return nil // someone else changed it concurrently; the job will not be retried needlessly
	}
	return err
}

// ruleFromDomain converts domain guard failures into API business errors.
func ruleFromDomain(err error) error {
	switch {
	case errors.Is(err, domain.ErrInvalidTransition):
		return Rule("invalid_transition", "%s", err.Error())
	case errors.Is(err, domain.ErrAssignmentsIncomplete):
		return Rule(err.Error(), "A batch needs at least one approver.")
	case errors.Is(err, domain.ErrDeadlineRequired):
		return Rule(err.Error(), "A deadline is required.")
	case errors.Is(err, domain.ErrDeadlinePast):
		return Rule(err.Error(), "The deadline must be in the future.")
	case errors.Is(err, domain.ErrNoPendingItems):
		return Rule(err.Error(), "The batch has no pending items.")
	case errors.Is(err, domain.ErrReasonRequired):
		return Rule(err.Error(), "A reason is required.")
	case errors.Is(err, domain.ErrItemsUndecided):
		return Rule(err.Error(), "Every item must be approved or rejected before confirming the review.")
	case errors.Is(err, domain.ErrNotProposer):
		return ErrForbidden
	}
	return err
}
