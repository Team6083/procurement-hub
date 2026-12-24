package service

import (
	"context"
	"errors"
	"log/slog"
	"net/url"
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/team6083/procurement-hub/server/internal/authz"
	"github.com/team6083/procurement-hub/server/internal/domain"
	"github.com/team6083/procurement-hub/server/internal/partbook"
	"github.com/team6083/procurement-hub/server/internal/store"
)

// JobVendorsSyncPartbook updates the linked vendors from partbook. There is
// one job (JobVendorsSyncPartbookKey); it reschedules itself after each run.
const (
	JobVendorsSyncPartbook    = "vendors.sync_partbook"
	JobVendorsSyncPartbookKey = JobVendorsSyncPartbook

	// SyncActor is the audit actor of changes made by the sync.
	SyncActor = "system:partbook"
)

// ErrPartbookDisabled means PARTBOOK_URL is unset (httpapi: 503 partbook_disabled).
var ErrPartbookDisabled = errors.New("partbook integration is disabled")

// NameConflict names the local vendor whose name or alias equals a company's name or one of its aliases.
type NameConflict struct {
	VendorID   bson.ObjectID
	VendorName string
}

// PartbookSupplier is a supplier company with the vendor already linked to it.
// NameConflict is set only for an unlinked company whose name or alias a vendor uses.
type PartbookSupplier struct {
	ID           string
	Name         string
	Website      string
	VendorID     *bson.ObjectID
	NameConflict *NameConflict
}

// ListPartbookSuppliers proxies one page of partbook's supplier companies and
// marks the ones that are already linked to a vendor.
func (s *Vendors) ListPartbookSuppliers(ctx context.Context, actor authz.Actor, q, cursor string) ([]PartbookSupplier, string, error) {
	if !canWriteVendors(actor) {
		return nil, "", ErrForbidden
	}
	if s.pb == nil {
		return nil, "", ErrPartbookDisabled
	}
	page, err := s.pb.ListSuppliers(ctx, strings.TrimSpace(q), cursor)
	if err != nil {
		return nil, "", err
	}
	out, err := s.annotate(ctx, page.Items)
	if err != nil {
		return nil, "", err
	}
	return out, page.NextCursor, nil
}

// annotate marks which companies are linked to a vendor and, for the unlinked
// ones, which local vendor uses their name or one of their aliases. Two
// queries for the whole slice.
func (s *Vendors) annotate(ctx context.Context, items []partbook.Company) ([]PartbookSupplier, error) {
	ids := make([]string, len(items))
	for i, c := range items {
		ids[i] = c.ID
	}
	linked, err := s.st.VendorsByPartbookCompanies(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]PartbookSupplier, len(items))
	companyKeys := make([][]string, len(items))
	var keys []string
	for i, c := range items {
		out[i] = PartbookSupplier{ID: c.ID, Name: c.Name, Website: c.Website}
		if v, ok := linked[c.ID]; ok {
			id := v.ID
			out[i].VendorID = &id
			continue
		}
		companyKeys[i] = companyNameKeys(&c)
		keys = append(keys, companyKeys[i]...)
	}
	owners, err := s.st.VendorsByKeys(ctx, keys) // one query per slice; same keys as checkKeys
	if err != nil {
		return nil, err
	}
	for i := range items {
		if out[i].VendorID != nil {
			continue
		}
		for _, v := range owners {
			if slices.Contains(companyKeys[i], v.NameKey) || slices.ContainsFunc(v.AliasKeys, func(k string) bool { return slices.Contains(companyKeys[i], k) }) {
				out[i].NameConflict = &NameConflict{VendorID: v.ID, VendorName: v.Name}
				break
			}
		}
	}
	return out, nil
}

// companyNameKeys returns the keys of a company's name and aliases: the keys
// checkKeys tests when the sync creates a vendor from the company.
func companyNameKeys(c *partbook.Company) []string {
	var keys []string
	for _, n := range append([]string{partbookName(c.Name)}, c.Aliases...) {
		if k := domain.NameKey(n); k != "" && !slices.Contains(keys, k) {
			keys = append(keys, k)
		}
	}
	return keys
}

// ListPartbookNameConflicts returns the supplier companies the sync skips: not
// linked, and a local vendor uses their name or one of their aliases. Sorted by name.
func (s *Vendors) ListPartbookNameConflicts(ctx context.Context, actor authz.Actor) ([]PartbookSupplier, error) {
	if !canWriteVendors(actor) {
		return nil, ErrForbidden
	}
	if s.pb == nil {
		return nil, ErrPartbookDisabled
	}
	out := []PartbookSupplier{}
	err := s.eachSupplierPage(ctx, func(items []partbook.Company) error {
		annotated, err := s.annotate(ctx, items)
		if err != nil {
			return err
		}
		for _, c := range annotated {
			if c.NameConflict != nil {
				out = append(out, c)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	slices.SortFunc(out, func(a, b PartbookSupplier) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return out, nil
}

// eachSupplierPage calls fn with every page of partbook's supplier companies.
// An upstream failure or an error from fn stops it.
func (s *Vendors) eachSupplierPage(ctx context.Context, fn func([]partbook.Company) error) error {
	for cursor := ""; ; {
		page, err := s.pb.ListSuppliers(ctx, "", cursor)
		if err != nil {
			return err
		}
		if err := fn(page.Items); err != nil {
			return err
		}
		if page.NextCursor == "" {
			return nil
		}
		cursor = page.NextCursor
	}
}

// supplier reads a company that may be linked: it must exist and be a supplier.
func (s *Vendors) supplier(ctx context.Context, id string) (*partbook.Company, error) {
	if s.pb == nil {
		return nil, ErrPartbookDisabled
	}
	c, err := s.pb.GetCompany(ctx, id)
	switch {
	case errors.Is(err, partbook.ErrNotFound):
		return nil, Rule("partbook_company_not_found", "partbook has no company with that id.")
	case err != nil:
		return nil, err
	case !c.IsSupplier:
		return nil, Rule("partbook_not_supplier", "That partbook company is not a supplier.")
	}
	return c, nil
}

// checkCompanyFree refuses a company another vendor is linked to. Run inside the write's transaction.
func (s *Vendors) checkCompanyFree(ctx context.Context, self bson.ObjectID, companyID string) error {
	other, err := s.st.VendorByPartbookCompany(ctx, companyID)
	if err != nil {
		return err
	}
	if other != nil && other.ID != self {
		return Rule("partbook_company_linked", "Vendor %q is already linked to that partbook company.", other.Name)
	}
	return nil
}

// ImportFromPartbook creates an active vendor linked to the company, taking
// its name, aliases, default currency and website from partbook.
func (s *Vendors) ImportFromPartbook(ctx context.Context, actor authz.Actor, companyID string) (*domain.Vendor, error) {
	if !canWriteVendors(actor) {
		return nil, ErrForbidden
	}
	companyID = strings.TrimSpace(companyID)
	if companyID == "" {
		return nil, Invalid("partbookCompanyId", "required")
	}
	c, err := s.supplier(ctx, companyID)
	if err != nil {
		return nil, err
	}
	return s.insertFromCompany(ctx, c, actor.UserID.Hex(), "vendor.created")
}

// insertFromCompany creates an active vendor linked to the company (name,
// aliases, default currency and website from partbook) and audits it as action
// by auditActor, in one transaction. It fails with vendor_name_taken when a
// vendor uses the name or an alias.
func (s *Vendors) insertFromCompany(ctx context.Context, c *partbook.Company, auditActor, action string) (*domain.Vendor, error) {
	v := &domain.Vendor{PartbookCompanyID: &c.ID}
	in := VendorInput{Name: partbookName(c.Name), Aliases: c.Aliases, Website: partbookWebsite(c.Website), DefaultCurrency: s.partbookCurrency(c), Active: true}
	if err := s.normalise(in, v); err != nil {
		return nil, err
	}
	err := s.st.WithTx(ctx, func(ctx context.Context) error {
		if err := s.checkCompanyFree(ctx, v.ID, c.ID); err != nil {
			return err
		}
		if err := s.checkKeys(ctx, v); err != nil {
			return err
		}
		if err := s.st.InsertVendor(ctx, v); err != nil {
			return mapVendorErr(err)
		}
		return s.audit.Record(ctx, domain.AuditEvent{Actor: auditActor, ObjectType: "vendor", ObjectID: v.ID.Hex(),
			Action: action, Changes: []domain.AuditChange{
				{Field: "name", From: nil, To: v.Name}, {Field: "partbookCompanyId", From: nil, To: c.ID}}})
	})
	return v, err
}

// ScheduleSyncPartbook asks for a sync run as soon as the job runner can take it; while a sync is
// running, one more run follows it.
func (s *Vendors) ScheduleSyncPartbook(ctx context.Context, actor authz.Actor) error {
	if !canWriteVendors(actor) {
		return ErrForbidden
	}
	if s.pb == nil {
		return ErrPartbookDisabled
	}
	return s.st.RequestJob(ctx, JobVendorsSyncPartbookKey, JobVendorsSyncPartbook)
}

// EnsureSyncJob creates the periodic job on startup when it does not exist.
func (s *Vendors) EnsureSyncJob(ctx context.Context) error {
	return s.st.EnsureJob(ctx, JobVendorsSyncPartbookKey, JobVendorsSyncPartbook, bsonNow())
}

// RunSyncJob is the job handler: it syncs, then schedules the next run after
// interval (0: no periodic run; only manual triggers), or at once when a sync
// was requested during the run. When the sync fails the runner retries the job
// with backoff, so nothing is rescheduled.
func (s *Vendors) RunSyncJob(ctx context.Context, j *store.Job, interval time.Duration) error {
	if s.pb == nil {
		return nil
	}
	if err := s.SyncPartbook(ctx); err != nil {
		return err
	}
	if interval <= 0 {
		return nil
	}
	return s.st.RescheduleJob(ctx, j.ID, j.LeaseOwner, bsonNow().Add(interval))
}

// SyncPartbook mirrors partbook's supplier companies. It lists all of them
// first; any upstream failure stops the run (nothing partial is read as
// "missing"). Then, per company: one without a vendor gets an active vendor
// (skipped and logged when its name collides with any vendor); a linked vendor
// follows the company's name and website and is reactivated when an earlier
// sync deactivated it. A linked vendor whose company is not listed is
// deactivated when partbook confirms the company is gone or no longer a
// supplier. A skipped vendor is logged, not an error.
func (s *Vendors) SyncPartbook(ctx context.Context) error {
	if s.pb == nil {
		return ErrPartbookDisabled
	}
	var listed []partbook.Company
	if err := s.eachSupplierPage(ctx, func(items []partbook.Company) error {
		listed = append(listed, items...)
		return nil
	}); err != nil {
		return err
	}
	linked, err := s.st.ListLinkedVendors(ctx)
	if err != nil {
		return err
	}
	byCompany := make(map[string]bson.ObjectID, len(linked))
	for _, v := range linked {
		byCompany[*v.PartbookCompanyID] = v.ID
	}
	inList := make(map[string]bool, len(listed))
	for i := range listed {
		c := &listed[i]
		inList[c.ID] = true
		var err error
		id, ok := byCompany[c.ID]
		if ok {
			err = s.syncOne(ctx, id, c)
		} else {
			_, err = s.insertFromCompany(ctx, c, SyncActor, "vendor.partbook_created")
		}
		if err := s.skipOrFail(err, c.ID); err != nil {
			return err
		}
	}
	for _, v := range linked {
		if inList[*v.PartbookCompanyID] {
			continue
		}
		c, err := s.pb.GetCompany(ctx, *v.PartbookCompanyID)
		gone := errors.Is(err, partbook.ErrNotFound)
		if err != nil && !gone {
			return err
		}
		if !gone && c.IsSupplier {
			continue // the list raced with a change; the next run decides
		}
		if err := s.skipOrFail(s.deactivateOne(ctx, v.ID, *v.PartbookCompanyID, gone), *v.PartbookCompanyID); err != nil {
			return err
		}
	}
	return nil
}

// skipOrFail logs and swallows the errors that only skip one vendor (a stale
// version, a rule such as a name collision) and returns the others.
func (s *Vendors) skipOrFail(err error, companyID string) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, ErrVersionConflict) {
		slog.Info("partbook sync: vendor changed meanwhile; next run will see it", "company", companyID)
		return nil
	}
	var re *RuleError
	if errors.As(err, &re) {
		slog.Warn("partbook sync: company skipped", "company", companyID, "code", re.Code, "error", re.Message)
		return nil
	}
	var ve *ValidationError
	if errors.As(err, &ve) {
		slog.Warn("partbook sync: company skipped", "company", companyID, "error", err.Error())
		return nil
	}
	return err
}

// syncOne applies a listed company to the vendor linked to it.
func (s *Vendors) syncOne(ctx context.Context, id bson.ObjectID, c *partbook.Company) error {
	return s.st.WithTx(ctx, func(ctx context.Context) error {
		old, err := s.st.GetVendor(ctx, id)
		if err != nil {
			return mapStore(err)
		}
		if !ptrIs(old.PartbookCompanyID, c.ID) {
			return ErrVersionConflict // unlinked or relinked since the list was read
		}
		next := &domain.Vendor{ID: id, PartbookCompanyID: old.PartbookCompanyID}
		in := VendorInput{Name: partbookName(c.Name), Aliases: c.Aliases, DefaultCurrency: s.partbookCurrency(c), // "": base currency
			Website: partbookWebsite(c.Website), Notes: old.Notes, Active: old.Active}
		if err := s.normalise(in, next); err != nil {
			return Rule("partbook_invalid_company", "partbook's name or website is not usable: %v", err)
		}
		reactivate := !old.Active && old.PartbookDeactivated
		changed := next.Name != old.Name || next.Website != old.Website ||
			!slices.Equal(next.Aliases, old.Aliases) || next.DefaultCurrency != old.DefaultCurrency
		if !changed && !reactivate {
			return nil
		}
		set := bson.D{}
		var unset []string
		var events []domain.AuditEvent
		if changed {
			if err := s.checkKeys(ctx, next); err != nil {
				return err
			}
			set = append(set, bson.E{Key: "name", Value: next.Name}, bson.E{Key: "website", Value: next.Website},
				bson.E{Key: "defaultCurrency", Value: next.DefaultCurrency},
				bson.E{Key: "aliases", Value: next.Aliases}, bson.E{Key: "nameKey", Value: next.NameKey})
			if len(next.AliasKeys) > 0 {
				set = append(set, bson.E{Key: "aliasKeys", Value: next.AliasKeys})
			} else {
				unset = append(unset, "aliasKeys") // null would collide in the partial unique index
			}
			ev := domain.AuditEvent{Actor: SyncActor, ObjectType: "vendor", ObjectID: id.Hex(), Action: "vendor.partbook_synced"}
			if next.Name != old.Name {
				ev.Changes = append(ev.Changes, domain.AuditChange{Field: "name", From: old.Name, To: next.Name})
			}
			if next.Website != old.Website {
				ev.Changes = append(ev.Changes, domain.AuditChange{Field: "website", From: old.Website, To: next.Website})
			}
			if !slices.Equal(next.Aliases, old.Aliases) {
				ev.Changes = append(ev.Changes, domain.AuditChange{Field: "aliases", From: old.Aliases, To: next.Aliases})
			}
			if next.DefaultCurrency != old.DefaultCurrency {
				ev.Changes = append(ev.Changes, domain.AuditChange{Field: "defaultCurrency", From: old.DefaultCurrency, To: next.DefaultCurrency})
			}
			events = append(events, ev)
		}
		if reactivate {
			set = append(set, bson.E{Key: "active", Value: true})
			unset = append(unset, "partbookDeactivated")
			events = append(events, domain.AuditEvent{Actor: SyncActor, ObjectType: "vendor", ObjectID: id.Hex(),
				Action: "vendor.partbook_reactivated", Changes: []domain.AuditChange{{Field: "active", From: false, To: true}},
				Comment: "The partbook company is a supplier again."})
		}
		if _, err := s.st.UpdateVendor(ctx, id, old.Version, set, unset...); err != nil {
			return mapVendorErr(err)
		}
		for _, ev := range events {
			if err := s.audit.Record(ctx, ev); err != nil {
				return err
			}
		}
		return nil
	})
}

// deactivateOne deactivates the vendor linked to a company partbook no longer
// lists as a supplier and marks it as deactivated by the sync. An inactive
// vendor is left as it is (its marker too).
func (s *Vendors) deactivateOne(ctx context.Context, id bson.ObjectID, companyID string, gone bool) error {
	return s.st.WithTx(ctx, func(ctx context.Context) error {
		old, err := s.st.GetVendor(ctx, id)
		if err != nil {
			return mapStore(err)
		}
		if !ptrIs(old.PartbookCompanyID, companyID) {
			return ErrVersionConflict
		}
		if !old.Active {
			return nil
		}
		ev := domain.AuditEvent{Actor: SyncActor, ObjectType: "vendor", ObjectID: id.Hex(), Action: "vendor.partbook_deactivated",
			Changes: []domain.AuditChange{{Field: "active", From: true, To: false}}, Comment: "The partbook company is no longer a supplier."}
		if gone {
			ev.Comment = "The partbook company no longer exists."
		}
		if _, err := s.st.UpdateVendor(ctx, id, old.Version, bson.D{{Key: "active", Value: false}, {Key: "partbookDeactivated", Value: true}}); err != nil {
			return mapVendorErr(err)
		}
		return s.audit.Record(ctx, ev)
	})
}

// partbookName trims a company name to what a vendor name may hold.
// partbookCurrency is the company's default currency when it is one the hub
// supports, else "" (normalise then uses the base currency).
func (s *Vendors) partbookCurrency(c *partbook.Company) string {
	cur := strings.ToUpper(strings.TrimSpace(c.DefaultCurrency))
	if cur == s.base || contains(s.supported, cur) {
		return cur
	}
	return ""
}

func partbookName(n string) string {
	n = strings.TrimSpace(n)
	if r := []rune(n); len(r) > 200 {
		n = string(r[:200])
	}
	return n
}

// partbookWebsite drops a website that is not an http(s) URL.
func partbookWebsite(w string) string {
	w = strings.TrimSpace(w)
	if u, err := url.Parse(w); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ""
	}
	return w
}

func ptrIs(p *string, v string) bool { return p != nil && *p == v }
