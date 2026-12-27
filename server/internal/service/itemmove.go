package service

import (
	"context"
	"sort"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/team6083/procurement-hub/server/internal/authz"
	"github.com/team6083/procurement-hub/server/internal/domain"
)

// maxMoveItems is how many items one move may name.
const maxMoveItems = 1000

// MoveItem is one item to move, with its version as the caller loaded it.
type MoveItem struct {
	ItemID  bson.ObjectID
	Version int64
}

// MoveInput moves items to an existing batch of the same team or, with NewBatch, to one created for them.
type MoveInput struct {
	Items    []MoveItem
	TargetID bson.ObjectID
	NewBatch *CreateBatchInput
}

// MoveResult is the target batch and the moved items as they are now.
type MoveResult struct {
	Batch *domain.Batch
	Items []domain.Item
}

// canMove: requesters move what they could edit or withdraw; team admins any item
// that is not decided, until the review of its batch is confirmed.
func canMove(actor authz.Actor, it *domain.Item, b *domain.Batch) bool {
	if it.Status != domain.ItemPending && it.Status != domain.ItemReturned {
		return false
	}
	if canModify(actor, it, b) {
		return true
	}
	if !actor.CanAdminTeam(b.TeamID) || proposalDraftReadOnly(actor, b) {
		return false
	}
	switch b.Status {
	case domain.BatchDraft, domain.BatchProposed, domain.BatchCollecting, domain.BatchReviewing:
		return true
	}
	return false
}

// moveTarget checks that the actor may move items into an existing batch now.
func moveTarget(actor authz.Actor, b *domain.Batch) error {
	switch b.Status {
	case domain.BatchDraft:
		if !actor.CanAdminTeam(b.TeamID) {
			return ErrForbidden
		}
	case domain.BatchProposalDraft, domain.BatchProposed:
		if b.CreatedBy != actor.UserID {
			return ErrForbidden
		}
	case domain.BatchCollecting:
		if !actor.IsMember(b.TeamID) && !actor.CanAdminTeam(b.TeamID) {
			return ErrForbidden
		}
	default:
		return Rule("batch_not_collecting", "The target batch is not accepting items.")
	}
	return nil
}

// batchRef names a batch in a move event. No title: whoever reads one of the
// batches may not be allowed to read the other.
func batchRef(b *domain.Batch) map[string]any {
	return map[string]any{"id": b.ID.Hex(), "number": b.Number}
}

// Move moves undecided items to another batch of the team, all or nothing. They
// get new numbers there; a returned item becomes pending again.
func (s *Items) Move(ctx context.Context, actor authz.Actor, sourceID bson.ObjectID, in MoveInput) (*MoveResult, error) {
	if len(in.Items) == 0 || len(in.Items) > maxMoveItems {
		return nil, Invalid("items", "between 1 and "+itoa(maxMoveItems)+" items are required")
	}
	ids, moving := make([]bson.ObjectID, len(in.Items)), map[bson.ObjectID]bool{}
	for i, m := range in.Items {
		if moving[m.ItemID] {
			return nil, Invalid("items", "each item may appear once")
		}
		ids[i], moving[m.ItemID] = m.ItemID, true
	}
	if (in.NewBatch == nil) == in.TargetID.IsZero() {
		return nil, Invalid("targetBatchId", "give either targetBatchId or newBatch")
	}
	if in.TargetID == sourceID {
		return nil, Invalid("targetBatchId", "must be another batch")
	}
	var targetID bson.ObjectID
	var moved []domain.Item
	// Everything is checked inside the transaction, and both batches are bumped, so a
	// concurrent status change of either one conflicts.
	err := s.st.WithTx(ctx, func(ctx context.Context) error {
		src, t, err := s.batches.load(ctx, actor, sourceID)
		if err != nil {
			return err
		}
		if t.Archived {
			return Rule("team_archived", "Archived teams are read-only.")
		}
		items, err := s.movableItems(ctx, actor, src, in.Items, ids)
		if err != nil {
			return err
		}
		var target *domain.Batch
		if in.NewBatch != nil {
			target, err = s.batches.create(ctx, actor, src.TeamID, *in.NewBatch)
		} else if target, _, err = s.batches.load(ctx, actor, in.TargetID); err == nil {
			if target.TeamID != src.TeamID {
				return Invalid("targetBatchId", "must be a batch of the same team")
			}
			err = moveTarget(actor, target)
		}
		if err != nil {
			return err
		}
		if target.Status == domain.BatchProposalDraft {
			for i := range items {
				if items[i].RequesterID != actor.UserID {
					return Rule("item_not_movable", "Only your own items can move to a proposal draft, because nobody else sees it.")
				}
			}
		}
		if err := s.checkItemLimit(ctx, target.ID, len(items)); err != nil {
			return err
		}
		last, err := s.st.NextItemSeqs(ctx, target.ID, len(items))
		if err != nil {
			return mapStore(err)
		}
		moved = make([]domain.Item, 0, len(items))
		var out, into []domain.AuditEvent
		for i := range items {
			it := &items[i]
			seq := last - len(items) + 1 + i
			set := bson.D{{Key: "batchId", Value: target.ID}, {Key: "seqNo", Value: seq}, {Key: "status", Value: domain.ItemPending},
				{Key: "review", Value: nil}, {Key: "resubmitNote", Value: ""}}
			if it.RelatedItemID != nil && !moving[*it.RelatedItemID] {
				set = append(set, bson.E{Key: "relatedItemId", Value: nil})
			}
			ni, err := s.st.UpdateItem(ctx, it.ID, it.Version, set)
			if err != nil {
				return mapStore(err)
			}
			moved = append(moved, *ni)
			changes := []domain.AuditChange{ch("batch", batchRef(src), batchRef(target)), ch("seqNo", it.SeqNo, seq)}
			if it.Status != ni.Status {
				changes = append(changes, ch("status", string(it.Status), string(ni.Status)))
			}
			out = append(out, s.event(actor.UserID.Hex(), src, ni, "item.moved_out", "", changes...))
			into = append(into, s.event(actor.UserID.Hex(), target, ni, "item.moved_in", "", changes...))
		}
		cleared, err := s.clearRelations(ctx, actor, src, moving)
		if err != nil {
			return err
		}
		out = append(out, cleared...)
		for _, id := range []bson.ObjectID{src.ID, target.ID} {
			if err := s.st.BumpBatch(ctx, id); err != nil {
				return mapStore(err)
			}
		}
		targetID = target.ID
		return s.audit.Record(ctx, append(out, into...)...)
	})
	if err != nil {
		return nil, err
	}
	b, _, err := s.batches.Get(ctx, actor, targetID)
	if err != nil {
		return nil, err
	}
	return &MoveResult{Batch: b, Items: moved}, nil
}

// clearRelations removes the relation of the items left in b that relate to one of gone, the items just
// moved out or deleted: a relation stays within its batch. It returns their audit events.
func (s *Items) clearRelations(ctx context.Context, actor authz.Actor, b *domain.Batch, gone map[bson.ObjectID]bool) ([]domain.AuditEvent, error) {
	items, err := s.st.ListItems(ctx, b.ID)
	if err != nil {
		return nil, err
	}
	var evs []domain.AuditEvent
	for i := range items {
		it := &items[i]
		if it.RelatedItemID == nil || !gone[*it.RelatedItemID] {
			continue
		}
		ni, err := s.st.UpdateItem(ctx, it.ID, it.Version, notAnEdit(it, bson.D{{Key: "relatedItemId", Value: nil}}))
		if err != nil {
			return nil, mapStore(err)
		}
		evs = append(evs, s.event(actor.UserID.Hex(), b, ni, "item.relation_cleared", "", ch("relatedItemId", it.RelatedItemID.Hex(), nil)))
	}
	return evs, nil
}

// movableItems loads the items to move, by number, and checks their versions and whether the actor may move them.
func (s *Items) movableItems(ctx context.Context, actor authz.Actor, src *domain.Batch, want []MoveItem, ids []bson.ObjectID) ([]domain.Item, error) {
	items, err := s.st.ItemsByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	byID := map[bson.ObjectID]*domain.Item{}
	for i := range items {
		if items[i].BatchID == src.ID {
			byID[items[i].ID] = &items[i]
		}
	}
	stale, results := false, make([]ItemVersionResult, len(want))
	for i, m := range want {
		it := byID[m.ItemID]
		if it == nil {
			return nil, Invalid("items", "unknown item in this batch")
		}
		results[i] = ItemVersionResult{ItemID: m.ItemID.Hex(), Stale: it.Version != m.Version}
		stale = stale || results[i].Stale
	}
	for i := range items {
		it := &items[i]
		if canMove(actor, it, src) {
			continue
		}
		if it.RequesterID != actor.UserID && !actor.CanAdminTeam(src.TeamID) {
			return nil, ErrForbidden
		}
		if !stale {
			return nil, Rule("item_not_movable", "Item #%d can no longer be moved.", it.SeqNo)
		}
	}
	if stale {
		return nil, &StaleItemsError{Items: results}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].SeqNo < items[j].SeqNo })
	return items, nil
}
