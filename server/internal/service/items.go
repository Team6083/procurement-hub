package service

import (
	"context"
	"errors"
	"slices"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/team6083/procurement-hub/server/internal/audit"
	"github.com/team6083/procurement-hub/server/internal/authz"
	"github.com/team6083/procurement-hub/server/internal/domain"
	"github.com/team6083/procurement-hub/server/internal/store"
)

// MaxItemsPerBatch caps non-withdrawn items in one batch. It is a
// variable only so tests can lower it.
var MaxItemsPerBatch = 5000

type Items struct {
	st      *store.Store
	audit   *audit.Log
	batches *Batches
}

func NewItems(st *store.Store, a *audit.Log, b *Batches) *Items {
	return &Items{st: st, audit: a, batches: b}
}

// ItemInput carries the user-editable item fields.
type ItemInput struct {
	SubgroupID         string
	Name               string
	VendorID           *bson.ObjectID // a vendor from the list, or nil with VendorName as free text
	VendorName         string
	SKU                string
	Quantity           int
	EstimatedUnitPrice domain.Money
	Priority           int
	Purpose            string
	Notes              string
	ProductURL         string
	NeededBy           *string // YYYY-MM-DD
	AutoFilledFields   []string
	LookupProvider     string
	RelatedItemID      *bson.ObjectID // create only: an item of the same batch
}

func (in ItemInput) fields() domain.ItemFields {
	return domain.ItemFields{
		SubgroupID: in.SubgroupID, Name: in.Name, VendorName: in.VendorName, SKU: in.SKU, Quantity: in.Quantity,
		EstimatedUnitPrice: in.EstimatedUnitPrice, Priority: in.Priority, Purpose: in.Purpose,
		Notes: in.Notes, ProductURL: in.ProductURL, NeededBy: in.NeededBy,
	}
}

// dateText is an optional date for the audit log: empty when unset.
func dateText(d *string) string {
	if d == nil {
		return ""
	}
	return *d
}

func sameID(a, b *bson.ObjectID) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// resolveVendor sets the item's vendor from the list when an id is given
// (name copied from the vendor). Without an id, a typed name that matches an
// active vendor's name or alias (case-insensitive) picks that vendor; any other
// text stays in vendorName with no vendor ("Other"). Names are matched only here
// and in MatchVendors: reading and grouping go by vendorId alone.
func (s *Items) resolveVendor(ctx context.Context, in *ItemInput) error {
	if in.VendorID == nil {
		in.VendorName = strings.TrimSpace(in.VendorName)
		if len([]rune(in.VendorName)) > 200 {
			return Invalid("vendorName", "at most 200 characters")
		}
		if in.VendorName == "" {
			return nil
		}
		vendors, err := s.st.ListVendors(ctx, false)
		if err != nil {
			return err
		}
		if v := matchVendor(vendors, in.VendorName); v != nil {
			id := v.ID
			in.VendorID, in.VendorName = &id, v.Name
		}
		return nil
	}
	v, err := s.st.GetVendor(ctx, *in.VendorID)
	if err != nil {
		return Invalid("vendorId", "unknown vendor")
	}
	in.VendorName = v.Name
	return nil
}

// validate checks an item's fields. stored is the item being edited or copied (nil for a new one): what it
// already has and the input leaves as it is stays allowed, namely an empty purpose for callers who are not
// team admins and a priority the team has turned off.
func (s *Items) validate(in ItemInput, t *domain.Team, actor authz.Actor, stored *domain.Item) error {
	errs := domain.ValidateItemFields(in.fields(), s.batches.supported, s.batches.cur)
	if in.Purpose == "" && !actor.CanAdminTeam(t.ID) && (stored == nil || stored.Purpose != "") {
		errs["purpose"] = "required"
	}
	if errs["priority"] == "" && !slices.Contains(t.EnabledPriorities, in.Priority) && (stored == nil || stored.Priority != in.Priority) {
		errs["priority"] = "the team does not use this priority"
	}
	if len(errs) > 0 {
		return validationFromMap(errs)
	}
	if in.SubgroupID != "" {
		for _, g := range t.Subgroups {
			if g.ID == in.SubgroupID && g.Active {
				return nil
			}
		}
		return Invalid("subgroupId", "unknown or inactive subgroup")
	}
	return nil
}

func (s *Items) event(actor string, b *domain.Batch, it *domain.Item, action string, comment string, changes ...domain.AuditChange) domain.AuditEvent {
	return domain.AuditEvent{
		Actor: actor, TeamIDs: []bson.ObjectID{b.TeamID}, BatchID: b.ID, ObjectType: "item", ObjectID: it.ID.Hex(),
		Action: action, Comment: comment, Changes: changes,
	}
}

// PurchaserItem is the item projection purchasers and receivers get: name, SKU,
// vendor, quantity, estimated unit price, purpose, priority,
// product link, needed-by date, requester, approver, team and batch. No notes, lookup data or other review data.
type PurchaserItem struct {
	ID                 bson.ObjectID     `json:"id"`
	TeamID             bson.ObjectID     `json:"teamId"`
	BatchID            bson.ObjectID     `json:"batchId"`
	SeqNo              int               `json:"seqNo"`
	RequesterID        bson.ObjectID     `json:"requesterId"`
	Name               string            `json:"name"`
	VendorID           *bson.ObjectID    `json:"vendorId"`
	VendorName         string            `json:"vendorName"`
	SKU                string            `json:"sku"`
	Quantity           int               `json:"quantity"`
	EstimatedUnitPrice domain.Money      `json:"estimatedUnitPrice"`
	Priority           int               `json:"priority"`
	Purpose            string            `json:"purpose"`
	ProductURL         string            `json:"productUrl"`
	NeededBy           *string           `json:"neededBy"`
	Requester          *PersonRef        `json:"requester"`
	Approver           *PersonRef        `json:"approver"`
	Status             domain.ItemStatus `json:"status"`
	Version            int64             `json:"version"`
}

func purchaserItem(it *domain.Item, users map[bson.ObjectID]domain.User) PurchaserItem {
	return PurchaserItem{ID: it.ID, TeamID: it.TeamID, BatchID: it.BatchID, SeqNo: it.SeqNo, RequesterID: it.RequesterID,
		Name: it.Name, VendorID: it.VendorID, VendorName: it.VendorName, SKU: it.SKU, Quantity: it.Quantity,
		EstimatedUnitPrice: it.EstimatedUnitPrice, Priority: it.Priority, Purpose: it.Purpose, ProductURL: it.ProductURL, NeededBy: it.NeededBy,
		Requester: personRef(it.RequesterID, users), Approver: approverRef(it, users), Status: it.Status, Version: it.Version}
}

// approverRef names who approved the item; nil unless it is approved.
func approverRef(it *domain.Item, users map[bson.ObjectID]domain.User) *PersonRef {
	if it.Status != domain.ItemApproved || it.Review == nil {
		return nil
	}
	return personRef(it.Review.By, users)
}

// itemPeople loads the requesters and approvers of items, in one query.
func itemPeople(ctx context.Context, st *store.Store, items []domain.Item) (map[bson.ObjectID]domain.User, error) {
	ids := map[bson.ObjectID]bool{}
	for i := range items {
		ids[items[i].RequesterID] = true
		if items[i].Status == domain.ItemApproved && items[i].Review != nil {
			ids[items[i].Review.By] = true
		}
	}
	return st.UsersByIDs(ctx, sortedIDs(ids))
}

// ItemView is an item with the summary of its linked vendor order lines.
type ItemView struct {
	domain.Item
	Lines    []LinkedLine `json:"lines"`
	Approver *PersonRef   `json:"approver"`
}

// List returns a batch's items to anyone who can read the batch. Every linked
// line is visible to them because they can read the batch.
// For a purchaser or receiver who cannot otherwise read a review-confirmed
// batch the result is []PurchaserItem: approved items, purchasing fields only.
func (s *Items) List(ctx context.Context, actor authz.Actor, batchID bson.ObjectID) (any, error) {
	_, _, restricted, err := s.batches.loadRestrictable(ctx, actor, batchID)
	if err != nil {
		return nil, err
	}
	items, err := s.st.ListItems(ctx, batchID)
	if err != nil {
		return nil, err
	}
	users, err := itemPeople(ctx, s.st, items)
	if err != nil {
		return nil, err
	}
	if restricted {
		out := []PurchaserItem{}
		for i := range items {
			if items[i].Status == domain.ItemApproved {
				out = append(out, purchaserItem(&items[i], users))
			}
		}
		return out, nil
	}
	ids := make([]bson.ObjectID, len(items))
	for i := range items {
		ids[i] = items[i].ID
	}
	linked, err := linkedLines(ctx, s.st, ids)
	if err != nil {
		return nil, err
	}
	out := make([]ItemView, len(items))
	for i, it := range items {
		out[i] = ItemView{Item: it, Lines: linked[it.ID], Approver: approverRef(&items[i], users)}
		if out[i].Lines == nil {
			out[i].Lines = []LinkedLine{}
		}
	}
	return out, nil
}

// Add creates an item: team members, while the batch is `proposed` (proposer
// only) or `collecting`; while it is `reviewing`, requesters who currently have
// a returned item in it and team admins.
func (s *Items) Add(ctx context.Context, actor authz.Actor, batchID bson.ObjectID, in ItemInput) (*domain.Item, error) {
	return s.add(ctx, actor, batchID, in, nil)
}

// add is Add; copied is the item a copy is made from, see validate.
func (s *Items) add(ctx context.Context, actor authz.Actor, batchID bson.ObjectID, in ItemInput, copied *domain.Item) (*domain.Item, error) {
	b, t, err := s.addable(ctx, actor, batchID)
	if err != nil {
		return nil, err
	}
	in.Name, in.Purpose = strings.TrimSpace(in.Name), strings.TrimSpace(in.Purpose)
	if in.SubgroupID == "" {
		in.SubgroupID = s.defaultSubgroup(ctx, actor, t)
	}
	if err := s.validate(in, t, actor, copied); err != nil {
		return nil, err
	}
	if err := s.resolveVendor(ctx, &in); err != nil {
		return nil, err
	}
	it := newItem(b, actor, in)
	if len(in.AutoFilledFields) > 0 {
		it.Lookup = &domain.LookupInfo{Provider: in.LookupProvider, FetchedAt: s.batches.now(), AutoFilledFields: in.AutoFilledFields}
	}
	if err := s.insert(ctx, actor, b, t, []*domain.Item{it}); err != nil {
		return nil, err
	}
	return it, nil
}

// addable loads a batch the actor may add items to now.
func (s *Items) addable(ctx context.Context, actor authz.Actor, batchID bson.ObjectID) (*domain.Batch, *domain.Team, error) {
	b, t, err := s.batches.load(ctx, actor, batchID)
	if err != nil {
		return nil, nil, err
	}
	if b.Status != domain.BatchReviewing && !actor.IsMember(t.ID) {
		return nil, nil, ErrForbidden
	}
	if t.Archived {
		return nil, nil, Rule("team_archived", "Archived teams are read-only.")
	}
	switch b.Status {
	case domain.BatchProposalDraft, domain.BatchProposed:
		if b.CreatedBy != actor.UserID {
			return nil, nil, ErrForbidden
		}
	case domain.BatchCollecting:
	case domain.BatchReviewing:
		if actor.CanAdminTeam(t.ID) {
			break
		}
		if !actor.IsMember(t.ID) {
			return nil, nil, ErrForbidden
		}
		existing, err := s.st.ListItems(ctx, b.ID)
		if err != nil {
			return nil, nil, err
		}
		if !slices.ContainsFunc(existing, func(it domain.Item) bool {
			return it.RequesterID == actor.UserID && it.Status == domain.ItemReturned
		}) {
			return nil, nil, ErrForbidden
		}
	default:
		return nil, nil, Rule("batch_not_collecting", "Batch is not accepting items.")
	}
	return b, t, nil
}

// defaultSubgroup is the subgroup of a new item without one: the actor's own.
func (s *Items) defaultSubgroup(ctx context.Context, actor authz.Actor, t *domain.Team) string {
	m, err := s.st.GetMembership(ctx, t.ID, actor.UserID)
	if err != nil {
		return ""
	}
	return domain.EffectiveSubgroup(t.Subgroups, m.DefaultSubgroupID, m.SSOSubgroupID)
}

func newItem(b *domain.Batch, actor authz.Actor, in ItemInput) *domain.Item {
	return &domain.Item{
		TeamID: b.TeamID, BatchID: b.ID, RequesterID: actor.UserID, Status: domain.ItemPending,
		SubgroupID: in.SubgroupID, Name: in.Name, VendorID: in.VendorID, VendorName: in.VendorName, SKU: in.SKU, Quantity: in.Quantity,
		EstimatedUnitPrice: in.EstimatedUnitPrice, Priority: in.Priority, Purpose: in.Purpose, Notes: in.Notes, ProductURL: in.ProductURL, NeededBy: in.NeededBy,
		RelatedItemID: in.RelatedItemID,
	}
}

// checkItemLimit refuses n more items when the batch cannot hold them.
func (s *Items) checkItemLimit(ctx context.Context, batchID bson.ObjectID, n int) error {
	counts, err := s.st.ItemCounts(ctx, batchID) // non-withdrawn items
	if err != nil {
		return err
	}
	for _, c := range counts {
		n += c
	}
	if n > MaxItemsPerBatch {
		return Rule("batch_item_limit", "A batch holds at most %d items.", MaxItemsPerBatch)
	}
	return nil
}

// insert stores new items of a batch checked by addable, in one transaction.
func (s *Items) insert(ctx context.Context, actor authz.Actor, b *domain.Batch, t *domain.Team, items []*domain.Item) error {
	duringReview := b.Status == domain.BatchReviewing
	return s.st.WithTx(ctx, func(ctx context.Context) error {
		if err := s.checkItemLimit(ctx, b.ID, len(items)); err != nil {
			return err
		}
		last, err := s.st.NextItemSeqs(ctx, b.ID, len(items))
		if err != nil {
			return mapStore(err)
		}
		evs := make([]domain.AuditEvent, 0, len(items))
		for i, it := range items {
			it.SeqNo = last - len(items) + 1 + i
			// Checked here, not before the transaction: a concurrent move or delete of the related item
			// writes the batch as NextItemSeqs does, so one of the two retries and sees the other.
			if it.RelatedItemID != nil {
				rel, err := s.st.GetItem(ctx, *it.RelatedItemID)
				if errors.Is(err, store.ErrNotFound) || (err == nil && rel.BatchID != b.ID) {
					return Invalid("relatedItemId", "must be an item of this batch")
				}
				if err != nil {
					return err
				}
			}
			if err := s.st.InsertItem(ctx, it); err != nil {
				return err
			}
			if duringReview {
				if err := s.notifyAddedDuringReview(ctx, actor, b, t, it); err != nil {
					return err
				}
			}
			evs = append(evs, s.event(actor.UserID.Hex(), b, it, "item.created", "",
				domain.AuditChange{Field: "status", From: "", To: string(it.Status)}))
		}
		if duringReview {
			if err := s.requireReviewing(ctx, b.ID); err != nil {
				return err
			}
		}
		if duringReview || b.Status == domain.BatchProposalDraft {
			// For a draft: excludes a concurrent delete or submit.
			if err := s.st.BumpBatch(ctx, b.ID); err != nil {
				return mapStore(err)
			}
		}
		return s.audit.Record(ctx, evs...)
	})
}

// notifyAddedDuringReview emits item.added_during_review to the batch's
// explicitly assigned approvers, or to the team's admins when there are none.
// No channel message.
func (s *Items) notifyAddedDuringReview(ctx context.Context, actor authz.Actor, b *domain.Batch, t *domain.Team, it *domain.Item) error {
	recipients := b.Assignments.Approvers
	if len(recipients) == 0 {
		ms, err := s.st.MembershipsByTeam(ctx, t.ID)
		if err != nil {
			return err
		}
		for _, m := range ms {
			if m.Effective() == domain.RoleAdmin {
				recipients = append(recipients, m.UserID)
			}
		}
	}
	for _, uid := range recipients {
		if uid == actor.UserID {
			continue
		}
		if err := s.st.Emit(ctx, store.EventRecord{Type: "item.added_during_review", Actor: actor.UserID.Hex(), TeamID: b.TeamID,
			BatchID: b.ID, ObjectID: it.ID.Hex(), Recipient: uid.Hex()}); err != nil {
			return err
		}
	}
	return nil
}

// loadItem fetches an item together with its batch/team and checks read access.
func (s *Items) loadItem(ctx context.Context, actor authz.Actor, id bson.ObjectID) (*domain.Item, *domain.Batch, *domain.Team, error) {
	it, err := s.st.GetItem(ctx, id)
	if err != nil {
		return nil, nil, nil, mapStore(err)
	}
	b, t, err := s.batches.load(ctx, actor, it.BatchID)
	if err != nil {
		return nil, nil, nil, err
	}
	return it, b, t, nil
}

// addedDuringReview derives "added while the batch is reviewing"
// instead of storing it: a never-reviewed pending item created after the batch
// entered its current `reviewing` status. Such items can only be withdrawn.
func addedDuringReview(it *domain.Item, b *domain.Batch) bool {
	return b.Status == domain.BatchReviewing && it.Status == domain.ItemPending && it.FirstReviewedAt == nil &&
		it.CreatedAt.After(b.StatusChangedAt)
}

// canModify implements "edit/withdraw own item" and the team-admin override.
// System admins hold every Team-admin permission.
func canModify(actor authz.Actor, it *domain.Item, b *domain.Batch) bool {
	if it.RequesterID == actor.UserID {
		switch {
		case it.Status == domain.ItemPending && (b.Status == domain.BatchProposalDraft || b.Status == domain.BatchProposed || b.Status == domain.BatchCollecting):
			return true
		case it.Status == domain.ItemReturned && b.Status == domain.BatchReviewing:
			return true
		case addedDuringReview(it, b):
			// Added during review: withdraw only.
			return true
		}
	}
	if addedDuringReview(it, b) && actor.CanAdminTeam(b.TeamID) {
		return true
	}
	return actor.CanAdminTeam(b.TeamID) && b.Status == domain.BatchCollecting &&
		(it.Status == domain.ItemPending || it.Status == domain.ItemReturned)
}

// Update edits item fields in place (full replacement of editable fields).
func (s *Items) Update(ctx context.Context, actor authz.Actor, id bson.ObjectID, version int64, in ItemInput) (*domain.Item, error) {
	it, b, t, err := s.loadItem(ctx, actor, id)
	if err != nil {
		return nil, err
	}
	if t.Archived {
		return nil, Rule("team_archived", "Archived teams are read-only.")
	}
	if !canModify(actor, it, b) {
		if proposalDraftReadOnly(actor, b) {
			return nil, ErrForbidden
		}
		if it.RequesterID == actor.UserID || actor.CanAdminTeam(b.TeamID) {
			return nil, Rule("item_not_editable", "This item can no longer be edited.")
		}
		return nil, ErrForbidden
	}
	in.Name, in.Purpose = strings.TrimSpace(in.Name), strings.TrimSpace(in.Purpose)
	if err := s.validate(in, t, actor, it); err != nil {
		return nil, err
	}
	// An unchanged typed name is not matched again: a vendor or alias added later must not move the item
	// because of an unrelated edit (MatchVendors does that on request).
	if name := strings.TrimSpace(in.VendorName); in.VendorID == nil && it.VendorID == nil && name == it.VendorName {
		in.VendorName = name
	} else if err := s.resolveVendor(ctx, &in); err != nil {
		return nil, err
	}
	set := bson.D{
		{Key: "subgroupId", Value: in.SubgroupID}, {Key: "name", Value: in.Name}, {Key: "vendorId", Value: in.VendorID}, {Key: "vendorName", Value: in.VendorName},
		{Key: "sku", Value: in.SKU}, {Key: "quantity", Value: in.Quantity},
		{Key: "estimatedUnitPrice", Value: in.EstimatedUnitPrice}, {Key: "priority", Value: in.Priority},
		{Key: "purpose", Value: in.Purpose}, {Key: "notes", Value: in.Notes}, {Key: "productUrl", Value: in.ProductURL}, {Key: "neededBy", Value: in.NeededBy},
	}
	changes := diffItem(it, in)
	if len(changes) == 0 {
		if it.Version != version {
			return nil, ErrVersionConflict
		}
		return it, nil
	}
	var out *domain.Item
	err = s.st.WithTx(ctx, func(ctx context.Context) error {
		ni, err := s.st.UpdateItem(ctx, it.ID, version, set)
		if err != nil {
			return mapStore(err)
		}
		out = ni
		return s.audit.Record(ctx, s.event(actor.UserID.Hex(), b, ni, "item.updated", "", changes...))
	})
	return out, err
}

func diffItem(it *domain.Item, in ItemInput) []domain.AuditChange {
	var ch []domain.AuditChange
	add := func(f string, from, to any) { ch = append(ch, domain.AuditChange{Field: f, From: from, To: to}) }
	if it.Name != in.Name {
		add("name", it.Name, in.Name)
	}
	if it.SubgroupID != in.SubgroupID {
		add("subgroupId", it.SubgroupID, in.SubgroupID)
	}
	if it.VendorName != in.VendorName || !sameID(it.VendorID, in.VendorID) {
		add("vendor", it.VendorName, in.VendorName)
	}
	if it.SKU != in.SKU {
		add("sku", it.SKU, in.SKU)
	}
	if it.Quantity != in.Quantity {
		add("quantity", it.Quantity, in.Quantity)
	}
	if !it.EstimatedUnitPrice.Amount.Equal(in.EstimatedUnitPrice.Amount.Decimal) || it.EstimatedUnitPrice.Currency != in.EstimatedUnitPrice.Currency {
		add("estimatedUnitPrice", it.EstimatedUnitPrice.Amount.String()+" "+it.EstimatedUnitPrice.Currency,
			in.EstimatedUnitPrice.Amount.String()+" "+in.EstimatedUnitPrice.Currency)
	}
	if it.Priority != in.Priority {
		add("priority", it.Priority, in.Priority)
	}
	if it.Purpose != in.Purpose {
		add("purpose", it.Purpose, in.Purpose)
	}
	if it.Notes != in.Notes {
		add("notes", it.Notes, in.Notes)
	}
	if it.ProductURL != in.ProductURL {
		add("productUrl", it.ProductURL, in.ProductURL)
	}
	if dateText(it.NeededBy) != dateText(in.NeededBy) {
		add("neededBy", dateText(it.NeededBy), dateText(in.NeededBy))
	}
	return ch
}

// Withdraw marks the item withdrawn (requester, or team admin while collecting).
func (s *Items) Withdraw(ctx context.Context, actor authz.Actor, id bson.ObjectID, version int64) (*domain.Item, error) {
	it, b, t, err := s.loadItem(ctx, actor, id)
	if err != nil {
		return nil, err
	}
	if t.Archived {
		return nil, Rule("team_archived", "Archived teams are read-only.")
	}
	if !canModify(actor, it, b) {
		if proposalDraftReadOnly(actor, b) {
			return nil, ErrForbidden
		}
		if it.RequesterID == actor.UserID || actor.CanAdminTeam(b.TeamID) {
			return nil, Rule("item_not_editable", "This item can no longer be withdrawn.")
		}
		return nil, ErrForbidden
	}
	return s.transitionItem(ctx, actor.UserID.Hex(), b, it, version, domain.EvWithdraw, "item.withdrawn", "", nil)
}

// canDelete reports whether the actor may delete the item: the
// requester for their own item, a team admin for any. Whether the item
// qualifies at all is itemDeletable.
func canDelete(actor authz.Actor, it *domain.Item, b *domain.Batch) bool {
	if proposalDraftReadOnly(actor, b) {
		return false
	}
	return it.RequesterID == actor.UserID || actor.CanAdminTeam(b.TeamID)
}

// itemDeletable is the "never reviewed" rule: a pending item that was never reviewed, in a draft,
// proposed or collecting batch.
func itemDeletable(it *domain.Item, b *domain.Batch) bool {
	switch b.Status {
	case domain.BatchDraft, domain.BatchProposalDraft, domain.BatchProposed, domain.BatchCollecting:
	default:
		return false
	}
	return it.Status == domain.ItemPending && it.FirstReviewedAt == nil
}

// Delete removes an item that was never reviewed (hard delete, no undo). The
// audit event keeps the full pre-delete content; seqNo is not reused and no
// notification is sent. Items that relate to it lose their relation.
func (s *Items) Delete(ctx context.Context, actor authz.Actor, id bson.ObjectID, version int64) error {
	it, b, t, err := s.loadItem(ctx, actor, id)
	if err != nil {
		return err
	}
	if t.Archived {
		return Rule("team_archived", "Archived teams are read-only.")
	}
	if !canDelete(actor, it, b) {
		return ErrForbidden
	}
	if it.Version != version {
		return ErrVersionConflict
	}
	if !itemDeletable(it, b) {
		return Rule("item_not_deletable", "This item can no longer be deleted; withdraw it instead.")
	}
	return s.st.WithTx(ctx, func(ctx context.Context) error {
		// The batch may have moved on since the check above.
		cur, err := s.st.GetBatch(ctx, b.ID)
		if err != nil {
			return mapStore(err)
		}
		if !itemDeletable(it, cur) {
			return Rule("item_not_deletable", "This item can no longer be deleted; withdraw it instead.")
		}
		if err := s.st.DeleteItem(ctx, it.ID, version); err != nil {
			return mapStore(err)
		}
		evs := []domain.AuditEvent{s.event(actor.UserID.Hex(), b, it, "item.deleted", "",
			domain.AuditChange{Field: "item", From: it, To: nil})}
		cleared, err := s.clearRelations(ctx, actor, b, map[bson.ObjectID]bool{it.ID: true})
		if err != nil {
			return err
		}
		if err := s.audit.Record(ctx, append(evs, cleared...)...); err != nil {
			return err
		}
		return s.st.BumpBatch(ctx, b.ID)
	})
}

// Resubmit sends a returned item back to review. The requester must have
// edited it since it was returned or give a non-blank reply note.
func (s *Items) Resubmit(ctx context.Context, actor authz.Actor, id bson.ObjectID, version int64, note string) (*domain.Item, error) {
	it, b, t, err := s.loadItem(ctx, actor, id)
	if err != nil {
		return nil, err
	}
	if t.Archived {
		return nil, Rule("team_archived", "Archived teams are read-only.")
	}
	if it.RequesterID != actor.UserID {
		return nil, ErrForbidden
	}
	if b.Status != domain.BatchReviewing || it.Status != domain.ItemReturned {
		return nil, Rule("invalid_transition", "Only returned items in a batch under review can be resubmitted.")
	}
	note = strings.TrimSpace(note)
	if it.Review != nil && it.Version <= it.Review.AtVersion && note == "" {
		return nil, Rule("item_not_edited", "Edit the item or add a reply note before resubmitting it.")
	}
	return s.transitionItemSet(ctx, actor.UserID.Hex(), b, it, version, domain.EvResubmit, "item.resubmitted", note, nil,
		bson.D{{Key: "resubmitNote", Value: note}})
}

// transitionItem applies a single event with audit and batch re-evaluation.
func (s *Items) transitionItem(ctx context.Context, actor string, b *domain.Batch, it *domain.Item, version int64,
	ev domain.ItemEvent, action, comment string, review *domain.Review) (*domain.Item, error) {
	return s.transitionItemSet(ctx, actor, b, it, version, ev, action, comment, review, nil)
}

// transitionItemSet is transitionItem that also sets `extra` fields.
func (s *Items) transitionItemSet(ctx context.Context, actor string, b *domain.Batch, it *domain.Item, version int64,
	ev domain.ItemEvent, action, comment string, review *domain.Review, extra bson.D) (*domain.Item, error) {
	to, err := domain.NextItemStatus(it.Status, ev)
	if err != nil {
		return nil, ruleFromDomain(err)
	}
	set := append(bson.D{{Key: "status", Value: to}}, extra...)
	if review != nil {
		review.AtVersion = version + 1
		set = append(set, bson.E{Key: "review", Value: review})
		if it.FirstReviewedAt == nil {
			set = append(set, bson.E{Key: "firstReviewedAt", Value: review.At})
		}
	}
	var out *domain.Item
	err = s.st.WithTx(ctx, func(ctx context.Context) error {
		if ev == domain.EvForceReject {
			if err := s.requireReviewing(ctx, b.ID); err != nil {
				return err
			}
		}
		ni, err := s.st.UpdateItem(ctx, it.ID, version, set)
		if err != nil {
			return mapStore(err)
		}
		out = ni
		if ev == domain.EvForceReject {
			if err := s.st.Emit(ctx, store.EventRecord{Type: "item.rejected", Actor: actor, TeamID: b.TeamID, BatchID: b.ID, ObjectID: it.ID.Hex()}); err != nil {
				return err
			}
		}
		if err := s.audit.Record(ctx, s.event(actor, b, ni, action, comment,
			domain.AuditChange{Field: "status", From: string(it.Status), To: string(to)})); err != nil {
			return err
		}
		return s.st.BumpBatch(ctx, b.ID) // review actions exclude confirm_review
	})
	return out, err
}

// ---- review ----

type Decision struct {
	ItemID   bson.ObjectID
	Decision string // approve | return | reject
	Comment  string
	Version  int64 // the item's version as the reviewer loaded it
}

type ReviewResult struct {
	Items []domain.Item
	Batch *domain.Batch
}

var decisionEvent = map[string]struct {
	ev       domain.ItemEvent
	recorded string
	action   string
}{
	"approve": {domain.EvApprove, "approved", "item.approved"},
	"return":  {domain.EvReturn, "returned", "item.returned"},
	"reject":  {domain.EvReject, "rejected", "item.rejected"},
}

// Review applies a list of decisions atomically: approvers (or team admins)
// while the batch is `reviewing`. `return` and `reject` need a comment.
func (s *Items) Review(ctx context.Context, actor authz.Actor, batchID bson.ObjectID, decisions []Decision) (*ReviewResult, error) {
	b, t, err := s.batches.load(ctx, actor, batchID)
	if err != nil {
		return nil, err
	}
	if !actor.HasBatchRole(t.ID, authzAssignments(b.Assignments), authz.BatchApprover) {
		return nil, ErrForbidden
	}
	if t.Archived {
		return nil, Rule("team_archived", "Archived teams are read-only.")
	}
	if b.Status != domain.BatchReviewing {
		return nil, Rule("batch_not_reviewing", "Batch is not under review.")
	}
	if len(decisions) == 0 || len(decisions) > 1000 {
		return nil, Invalid("decisions", "between 1 and 1000 decisions are required")
	}
	seen := map[bson.ObjectID]bool{}
	for i, d := range decisions {
		if _, ok := decisionEvent[d.Decision]; !ok {
			return nil, InvalidCode("decisions["+itoa(i)+"].decision", CodeInvalid, "unknown decision")
		}
		if d.Decision != "approve" && strings.TrimSpace(d.Comment) == "" {
			return nil, InvalidCode("decisions["+itoa(i)+"].comment", CodeRequired, "a comment is required to "+d.Decision)
		}
		if seen[d.ItemID] {
			return nil, InvalidCode("decisions["+itoa(i)+"].itemId", CodeDuplicate, "duplicate item")
		}
		seen[d.ItemID] = true
	}

	res := &ReviewResult{}
	err = s.st.WithTx(ctx, func(ctx context.Context) error {
		if err := s.requireReviewing(ctx, b.ID); err != nil {
			return err
		}
		res.Items = res.Items[:0]
		var evs []domain.AuditEvent
		now := s.batches.now()
		// Check every version first, in this transaction, so a stale item fails the whole batch before any write.
		stale := &StaleItemsError{Items: make([]ItemVersionResult, 0, len(decisions))}
		anyStale := false
		current := make([]*domain.Item, len(decisions))
		for i, d := range decisions {
			it, err := s.st.GetItem(ctx, d.ItemID)
			if err != nil || it.BatchID != b.ID {
				return Invalid("decisions", d.ItemID.Hex()+" is not an item of this batch")
			}
			current[i] = it
			isStale := it.Version != d.Version
			anyStale = anyStale || isStale
			stale.Items = append(stale.Items, ItemVersionResult{ItemID: d.ItemID.Hex(), Stale: isStale})
		}
		if anyStale {
			return stale
		}
		for i, d := range decisions {
			it := current[i]
			meta := decisionEvent[d.Decision]
			to, err := domain.NextItemStatus(it.Status, meta.ev)
			if err != nil {
				return Rule("item_not_reviewable", "Item #%d is %s and cannot be %s.", it.SeqNo, it.Status, meta.recorded)
			}
			comment := strings.TrimSpace(d.Comment)
			set := bson.D{
				{Key: "status", Value: to},
				{Key: "review", Value: domain.Review{Decision: meta.recorded, By: actor.UserID, At: now, Comment: comment, AtVersion: it.Version + 1}},
			}
			if it.FirstReviewedAt == nil {
				set = append(set, bson.E{Key: "firstReviewedAt", Value: now})
			}
			ni, err := s.st.UpdateItem(ctx, it.ID, it.Version, set)
			if err != nil {
				return mapStore(err)
			}
			res.Items = append(res.Items, *ni)
			evs = append(evs, s.event(actor.UserID.Hex(), b, ni, meta.action, comment,
				domain.AuditChange{Field: "status", From: string(it.Status), To: string(to)}))
			if d.Decision != "approve" {
				if err := s.st.Emit(ctx, store.EventRecord{Type: meta.action, Actor: actor.UserID.Hex(), TeamID: b.TeamID, BatchID: b.ID, ObjectID: it.ID.Hex()}); err != nil {
					return err
				}
			}
		}
		if err := s.audit.Record(ctx, evs...); err != nil {
			return err
		}
		if err := s.st.BumpBatch(ctx, b.ID); err != nil {
			return err
		}
		nb, err := s.st.GetBatch(ctx, b.ID)
		res.Batch = nb
		return err
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

// ForceReject lets a team admin reject a pending or returned item during review.
func (s *Items) ForceReject(ctx context.Context, actor authz.Actor, id bson.ObjectID, version int64, reason string) (*domain.Item, error) {
	it, b, t, err := s.loadItem(ctx, actor, id)
	if err != nil {
		return nil, err
	}
	if !actor.CanAdminTeam(t.ID) {
		return nil, ErrForbidden
	}
	if t.Archived {
		return nil, Rule("team_archived", "Archived teams are read-only.")
	}
	if b.Status != domain.BatchReviewing {
		return nil, Rule("batch_not_reviewing", "Batch is not under review.")
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return nil, Invalid("reason", "required")
	}
	return s.transitionItem(ctx, actor.UserID.Hex(), b, it, version, domain.EvForceReject, "item.force_rejected", reason,
		&domain.Review{Decision: "rejected", By: actor.UserID, At: s.batches.now(), Comment: reason, Forced: true})
}

// UndoReview returns an approved, rejected or returned item to pending
// before the review is confirmed. The reviewer who made
// the decision and team admins may undo.
func (s *Items) UndoReview(ctx context.Context, actor authz.Actor, id bson.ObjectID, version int64, reason string) (*domain.Item, error) {
	it, b, t, err := s.loadItem(ctx, actor, id)
	if err != nil {
		return nil, err
	}
	if t.Archived {
		return nil, Rule("team_archived", "Archived teams are read-only.")
	}
	if it.Review == nil || (!actor.CanAdminTeam(t.ID) && it.Review.By != actor.UserID) {
		return nil, ErrForbidden
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return nil, Invalid("reason", "required")
	}
	if b.Status != domain.BatchReviewing {
		return nil, &BlockedError{Blockers: []Blocker{{Type: "batch", ID: b.ID.Hex(), Label: "review confirmed"}}}
	}
	prev := it.Review.Decision
	var out *domain.Item
	err = s.st.WithTx(ctx, func(ctx context.Context) error {
		// The confirmation may have happened since the check above.
		if cur, err := s.st.GetBatch(ctx, b.ID); err != nil {
			return mapStore(err)
		} else if cur.Status != domain.BatchReviewing {
			return &BlockedError{Blockers: []Blocker{{Type: "batch", ID: b.ID.Hex(), Label: "review confirmed"}}}
		}
		to, err := domain.NextItemStatus(it.Status, domain.EvUndoDecision)
		if err != nil {
			return ruleFromDomain(err)
		}
		ni, err := s.st.UpdateItem(ctx, it.ID, version, bson.D{{Key: "status", Value: to}, {Key: "review", Value: nil}})
		if err != nil {
			return mapStore(err)
		}
		out = ni
		if err := s.st.BumpBatch(ctx, b.ID); err != nil {
			return err
		}
		if prev == "returned" || prev == "rejected" { // approvals have no catalog event
			if err := s.st.Emit(ctx, store.EventRecord{Type: "item." + prev, Actor: actor.UserID.Hex(), TeamID: b.TeamID, BatchID: b.ID, ObjectID: it.ID.Hex(), Undone: true}); err != nil {
				return err
			}
		}
		return s.audit.Record(ctx, s.event(actor.UserID.Hex(), b, ni, "item.review_undone", reason,
			domain.AuditChange{Field: "status", From: string(it.Status), To: string(to)}))
	})
	return out, err
}

// Copy creates a new pending item in the same batch from a withdrawn one:
// the requester or a team admin, while the batch accepts items.
func (s *Items) Copy(ctx context.Context, actor authz.Actor, id bson.ObjectID, version int64) (*domain.Item, error) {
	it, _, t, err := s.loadItem(ctx, actor, id)
	if err != nil {
		return nil, err
	}
	if it.Status != domain.ItemWithdrawn {
		return nil, Rule("invalid_transition", "Only withdrawn items can be copied.")
	}
	if it.RequesterID != actor.UserID && !actor.CanAdminTeam(t.ID) {
		return nil, ErrForbidden
	}
	if it.Version != version {
		return nil, ErrVersionConflict
	}
	return s.add(ctx, actor, it.BatchID, ItemInput{
		SubgroupID: it.SubgroupID, Name: it.Name, VendorID: it.VendorID, VendorName: it.VendorName, SKU: it.SKU, Quantity: it.Quantity,
		EstimatedUnitPrice: it.EstimatedUnitPrice, Priority: it.Priority, Purpose: it.Purpose, Notes: it.Notes, ProductURL: it.ProductURL, NeededBy: it.NeededBy,
	}, it)
}

// SetNeededBy changes the needed-by date of an approved item that is still being purchased, without a new
// review: team admins and system admins.
func (s *Items) SetNeededBy(ctx context.Context, actor authz.Actor, id bson.ObjectID, version int64, date *string) (*domain.Item, error) {
	it, b, t, err := s.loadItem(ctx, actor, id)
	if err != nil {
		return nil, err
	}
	if !actor.CanAdminTeam(t.ID) {
		return nil, ErrForbidden
	}
	if t.Archived {
		return nil, Rule("team_archived", "Archived teams are read-only.")
	}
	if date != nil {
		if err := validDate("neededBy", *date); err != nil {
			return nil, err
		}
	}
	if it.Version != version {
		return nil, ErrVersionConflict
	}
	if it.Status != domain.ItemApproved || b.ReviewConfirmation == nil || b.ReviewConfirmation.PurchaseOutside ||
		(it.Fulfillment != nil && it.Fulfillment.Finished()) {
		return nil, Rule("invalid_transition", "Only approved items that are still being purchased can get another needed-by date.")
	}
	if dateText(it.NeededBy) == dateText(date) {
		return it, nil
	}
	var out *domain.Item
	err = s.st.WithTx(ctx, func(ctx context.Context) error {
		// Checked again here: the batch may have left purchasing since it was loaded.
		cur, err := s.st.GetBatch(ctx, b.ID)
		if err != nil {
			return mapStore(err)
		}
		if cur.ReviewConfirmation == nil {
			return Rule("invalid_transition", "The review of this batch is no longer confirmed.")
		}
		if out, err = s.st.UpdateItem(ctx, it.ID, version, bson.D{{Key: "neededBy", Value: date}}); err != nil {
			return mapStore(err)
		}
		if err := s.st.BumpBatch(ctx, b.ID); err != nil {
			return err
		}
		return s.audit.Record(ctx, s.event(actor.UserID.Hex(), b, out, "item.needed_by_changed", "",
			domain.AuditChange{Field: "neededBy", From: dateText(it.NeededBy), To: dateText(date)}))
	})
	return out, err
}

// purchasingGate loads an item for a purchaser action: the item must be
// approved in a review-confirmed batch that is not purchased outside.
func (s *Items) purchasingGate(ctx context.Context, actor authz.Actor, id bson.ObjectID) (*domain.Item, *domain.Batch, error) {
	if !actor.IsPurchaser {
		if _, _, _, err := s.loadItem(ctx, actor, id); err != nil {
			return nil, nil, err
		}
		return nil, nil, ErrForbidden
	}
	// Purchasers work on any review-confirmed batch without the team
	// visibility check.
	it, err := s.st.GetItem(ctx, id)
	if err != nil {
		return nil, nil, mapStore(err)
	}
	b, t, _, err := s.batches.loadRestrictable(ctx, actor, it.BatchID)
	if err != nil {
		return nil, nil, err
	}
	if t.Archived {
		return nil, nil, Rule("team_archived", "Archived teams are read-only.")
	}
	if it.Status != domain.ItemApproved || b.ReviewConfirmation == nil || b.ReviewConfirmation.PurchaseOutside {
		return nil, nil, Rule("invalid_transition", "Only approved items of a review-confirmed batch can be marked.")
	}
	return it, b, nil
}

// MarkUnpurchasable marks an approved item as not buyable, or "don't buy the
// remaining quantity" when it already has placed lines.
func (s *Items) MarkUnpurchasable(ctx context.Context, actor authz.Actor, id bson.ObjectID, version int64, reason string) (*domain.Item, error) {
	it, b, err := s.purchasingGate(ctx, actor, id)
	if err != nil {
		return nil, err
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return nil, Invalid("reason", "required")
	}
	return s.setUnpurchasable(ctx, actor, b, it, version, reason, true)
}

// UndoUnpurchasable removes the mark.
func (s *Items) UndoUnpurchasable(ctx context.Context, actor authz.Actor, id bson.ObjectID, version int64, reason string) (*domain.Item, error) {
	it, b, err := s.purchasingGate(ctx, actor, id)
	if err != nil {
		return nil, err
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return nil, Invalid("reason", "required")
	}
	if it.Unpurchasable == nil {
		return nil, Rule("invalid_transition", "The item is not marked unpurchasable.")
	}
	return s.setUnpurchasable(ctx, actor, b, it, version, reason, false)
}

func (s *Items) setUnpurchasable(ctx context.Context, actor authz.Actor, b *domain.Batch, it *domain.Item, version int64, reason string, mark bool) (*domain.Item, error) {
	var out *domain.Item
	err := s.st.WithTx(ctx, func(ctx context.Context) error {
		if mark {
			if it.Unpurchasable != nil {
				return Rule("invalid_transition", "The item is already marked unpurchasable.")
			}
			lines, err := s.batches.linesOf(ctx, it.ID)
			if err != nil {
				return err
			}
			var blockers []Blocker
			for _, l := range lines {
				if l.Status == domain.LineDraft {
					label := "draft line"
					if o, err := s.st.GetVendorOrder(ctx, l.VendorOrderID); err == nil {
						label = "VO-" + itoa(o.Number) + " draft line #" + itoa(l.LineNo)
					}
					blockers = append(blockers, Blocker{Type: "vendor_order_line", ID: l.ID.Hex(), Label: label, ParentID: l.VendorOrderID.Hex()})
				}
			}
			if len(blockers) > 0 {
				return &BlockedError{Blockers: blockers}
			}
			// The mark means "do not purchase the rest"; with nothing left to purchase it would only hide
			// received or closed progress behind "unpurchasable".
			if it.ToPurchaseQuantity <= 0 {
				return Rule("invalid_transition", "Nothing is left to purchase for this item.")
			}
		}
		var val any
		if mark {
			val = domain.UnpurchasableMark{By: actor.UserID, At: s.batches.now(), Reason: reason}
		}
		ni, err := s.st.UpdateItem(ctx, it.ID, version, bson.D{{Key: "unpurchasable", Value: val}})
		if err != nil {
			return mapStore(err)
		}
		// The write above bumped the item; refresh recomputes on that version.
		if err := s.batches.refreshItem(ctx, b, ni); err != nil {
			return err
		}
		if out, err = s.st.GetItem(ctx, it.ID); err != nil {
			return mapStore(err)
		}
		if err := s.st.BumpBatch(ctx, b.ID); err != nil {
			return err
		}
		if err := s.batches.DeriveStatus(ctx, b.ID); err != nil {
			return err
		}
		action, typ := "item.unpurchasable", "item.unpurchasable"
		if !mark {
			action = "item.unpurchasable_undone"
		}
		if err := s.st.Emit(ctx, store.EventRecord{Type: typ, Actor: actor.UserID.Hex(), TeamID: b.TeamID, BatchID: b.ID, ObjectID: it.ID.Hex(), Undone: !mark}); err != nil {
			return err
		}
		return s.audit.Record(ctx, s.event(actor.UserID.Hex(), b, out, action, reason,
			domain.AuditChange{Field: "unpurchasable", From: it.Unpurchasable != nil, To: mark}))
	})
	return out, err
}

// MarkExternal marks an approved item as handled outside the system: it leaves the purchasing queue and counts as done.
func (s *Items) MarkExternal(ctx context.Context, actor authz.Actor, id bson.ObjectID, version int64, reason string) (*domain.Item, error) {
	it, b, err := s.purchasingGate(ctx, actor, id)
	if err != nil {
		return nil, err
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return nil, Invalid("reason", "required")
	}
	return s.setExternal(ctx, actor, b, it, version, reason, true)
}

// UndoExternal removes the handled-outside mark.
func (s *Items) UndoExternal(ctx context.Context, actor authz.Actor, id bson.ObjectID, version int64, reason string) (*domain.Item, error) {
	it, b, err := s.purchasingGate(ctx, actor, id)
	if err != nil {
		return nil, err
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return nil, Invalid("reason", "required")
	}
	if it.External == nil {
		return nil, Rule("item_not_external", "The item is not marked as handled outside the system.")
	}
	return s.setExternal(ctx, actor, b, it, version, reason, false)
}

func (s *Items) setExternal(ctx context.Context, actor authz.Actor, b *domain.Batch, it *domain.Item, version int64, reason string, mark bool) (*domain.Item, error) {
	var out *domain.Item
	err := s.st.WithTx(ctx, func(ctx context.Context) error {
		if mark {
			if it.External != nil {
				return Rule("item_already_external", "The item is already marked as handled outside the system.")
			}
			if it.Unpurchasable != nil {
				return Rule("item_marked_unpurchasable", "The item is marked unpurchasable; undo that mark first.")
			}
			lines, err := s.batches.linesOf(ctx, it.ID)
			if err != nil {
				return err
			}
			if len(lines) > 0 {
				return Rule("item_has_order_lines", "The item has vendor order lines; remove them first.")
			}
		}
		var val any
		if mark {
			val = domain.ExternalMark{By: actor.UserID, At: s.batches.now(), Reason: reason}
		}
		ni, err := s.st.UpdateItem(ctx, it.ID, version, bson.D{{Key: "external", Value: val}})
		if err != nil {
			return mapStore(err)
		}
		if err := s.batches.refreshItem(ctx, b, ni); err != nil {
			return err
		}
		if out, err = s.st.GetItem(ctx, it.ID); err != nil {
			return mapStore(err)
		}
		if err := s.st.BumpBatch(ctx, b.ID); err != nil {
			return err
		}
		if err := s.batches.DeriveStatus(ctx, b.ID); err != nil {
			return err
		}
		action := "item.external"
		if !mark {
			action = "item.external_undone"
		}
		if err := s.st.Emit(ctx, store.EventRecord{Type: "item.external", Actor: actor.UserID.Hex(), TeamID: b.TeamID, BatchID: b.ID, ObjectID: it.ID.Hex(), Undone: !mark}); err != nil {
			return err
		}
		return s.audit.Record(ctx, s.event(actor.UserID.Hex(), b, out, action, reason,
			domain.AuditChange{Field: "external", From: it.External != nil, To: mark}))
	})
	return out, err
}

// MatchedVendor is one vendor that MatchVendors linked items to.
type MatchedVendor struct {
	VendorID   bson.ObjectID `json:"vendorId"`
	VendorName string        `json:"vendorName"`
	Count      int           `json:"count"`
}

// MatchVendorsResult is the outcome of MatchVendors.
type MatchVendorsResult struct {
	Batch          *domain.Batch   `json:"batch"`
	Linked         []MatchedVendor `json:"linked"`
	UnmatchedCount int             `json:"unmatchedCount"`
}

// notAnEdit completes the fields of a write to it that is not an edit by the requester: a returned
// item not edited since must still count as not edited, although the write bumps its version.
func notAnEdit(it *domain.Item, set bson.D) bson.D {
	if it.Review != nil && it.Version <= it.Review.AtVersion {
		set = append(set, bson.E{Key: "review.atVersion", Value: it.Version + 1})
	}
	return set
}

// MatchVendors matches the typed vendor names of a batch's items to the vendor list again, for vendors
// and aliases added after the items were written. Items that already have a vendor, are withdrawn or rejected,
// or are on a vendor order stay as they are. Team admins and purchasers.
func (s *Items) MatchVendors(ctx context.Context, actor authz.Actor, batchID bson.ObjectID, version int64) (*MatchVendorsResult, error) {
	b, t, _, err := s.batches.loadRestrictable(ctx, actor, batchID)
	if err != nil {
		return nil, err
	}
	if (!actor.IsPurchaser && !actor.CanAdminTeam(t.ID)) || proposalDraftReadOnly(actor, b) {
		return nil, ErrForbidden
	}
	if t.Archived {
		return nil, Rule("team_archived", "Archived teams are read-only.")
	}
	var res *MatchVendorsResult
	err = s.st.WithTx(ctx, func(ctx context.Context) error {
		res = &MatchVendorsResult{Linked: []MatchedVendor{}}
		cur, err := s.st.GetBatch(ctx, b.ID)
		if err != nil {
			return mapStore(err)
		}
		if cur.Version != version {
			return ErrVersionConflict
		}
		switch cur.Status {
		case domain.BatchCompleted, domain.BatchCancelled, domain.BatchProposalRejected:
			return Rule("batch_closed", "Closed batches cannot be changed.")
		}
		res.Batch = cur
		vendors, err := s.st.ListVendors(ctx, false)
		if err != nil {
			return err
		}
		items, err := s.st.ListItems(ctx, b.ID)
		if err != nil {
			return err
		}
		var evs []domain.AuditEvent
		at := map[bson.ObjectID]int{} // vendor id to its index in res.Linked
		for i := range items {
			it := &items[i]
			if it.VendorID != nil || it.VendorName == "" || it.Status == domain.ItemWithdrawn || it.Status == domain.ItemRejected {
				continue
			}
			v := matchVendor(vendors, it.VendorName)
			if v == nil {
				res.UnmatchedCount++
				continue
			}
			lines, err := s.batches.linesOf(ctx, it.ID)
			if err != nil {
				return err
			}
			if len(lines) > 0 {
				continue
			}
			set := notAnEdit(it, bson.D{{Key: "vendorId", Value: v.ID}, {Key: "vendorName", Value: v.Name}})
			ni, err := s.st.UpdateItem(ctx, it.ID, it.Version, set)
			if err != nil {
				return mapStore(err)
			}
			evs = append(evs, s.event(actor.UserID.Hex(), b, ni, "item.vendor_matched", "",
				domain.AuditChange{Field: "vendor", From: it.VendorName, To: v.Name}))
			n, ok := at[v.ID]
			if !ok {
				n = len(res.Linked)
				at[v.ID] = n
				res.Linked = append(res.Linked, MatchedVendor{VendorID: v.ID, VendorName: v.Name})
			}
			res.Linked[n].Count++
		}
		if len(evs) == 0 {
			return nil
		}
		if res.Batch, err = s.st.UpdateBatch(ctx, b.ID, version, bson.D{}); err != nil {
			return mapStore(err)
		}
		return s.audit.Record(ctx, evs...)
	})
	if err != nil {
		return nil, err
	}
	if err := s.batches.hydrateCost(ctx, res.Batch); err != nil {
		return nil, err
	}
	return res, nil
}

func authzAssignments(a domain.Assignments) authz.Assignments {
	return authz.Assignments{Approvers: a.Approvers, Purchasers: a.Purchasers}
}

func itoa(i int) string { return strconvItoa(i) }

// requireReviewing re-reads the batch inside the caller's transaction and
// fails unless it is still under review (guards review actions against a
// concurrent confirm_review).
func (s *Items) requireReviewing(ctx context.Context, batchID bson.ObjectID) error {
	cur, err := s.st.GetBatch(ctx, batchID)
	if err != nil {
		return mapStore(err)
	}
	if cur.Status != domain.BatchReviewing {
		return Rule("batch_not_reviewing", "Batch is not under review.")
	}
	return nil
}
