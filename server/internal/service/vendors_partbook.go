package service

import (
	"context"
	"errors"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/team6083/procurement-hub/server/internal/authz"
	"github.com/team6083/procurement-hub/server/internal/domain"
	"github.com/team6083/procurement-hub/server/internal/partbook"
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

// PartbookSupplier is a supplier company with the vendor already linked to it.
type PartbookSupplier struct {
	ID       string
	Name     string
	Website  string
	VendorID *bson.ObjectID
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
	ids := make([]string, len(page.Items))
	for i, c := range page.Items {
		ids[i] = c.ID
	}
	linked, err := s.st.VendorsByPartbookCompanies(ctx, ids)
	if err != nil {
		return nil, "", err
	}
	out := make([]PartbookSupplier, len(page.Items))
	for i, c := range page.Items {
		out[i] = PartbookSupplier{ID: c.ID, Name: c.Name, Website: c.Website}
		if v, ok := linked[c.ID]; ok {
			id := v.ID
			out[i].VendorID = &id
		}
	}
	return out, page.NextCursor, nil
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
// its name and website from partbook.
func (s *Vendors) ImportFromPartbook(ctx context.Context, actor authz.Actor, companyID, currency string) (*domain.Vendor, error) {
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
	v := &domain.Vendor{PartbookCompanyID: &c.ID}
	in := VendorInput{Name: partbookName(c.Name), Website: partbookWebsite(c.Website), DefaultCurrency: currency, Active: true}
	if err := s.normalise(in, v); err != nil {
		return nil, err
	}
	err = s.st.WithTx(ctx, func(ctx context.Context) error {
		if err := s.checkCompanyFree(ctx, v.ID, c.ID); err != nil {
			return err
		}
		if err := s.checkKeys(ctx, v); err != nil {
			return err
		}
		if err := s.st.InsertVendor(ctx, v); err != nil {
			return mapVendorErr(err)
		}
		return s.audit.Record(ctx, domain.AuditEvent{Actor: actor.UserID.Hex(), ObjectType: "vendor", ObjectID: v.ID.Hex(),
			Action: "vendor.created", Changes: []domain.AuditChange{
				{Field: "name", From: nil, To: v.Name}, {Field: "partbookCompanyId", From: nil, To: c.ID}}})
	})
	return v, err
}

// ScheduleSyncPartbook asks for a sync run as soon as the job runner can take it.
func (s *Vendors) ScheduleSyncPartbook(ctx context.Context, actor authz.Actor) error {
	if !canWriteVendors(actor) {
		return ErrForbidden
	}
	if s.pb == nil {
		return ErrPartbookDisabled
	}
	return s.st.UpsertJob(ctx, JobVendorsSyncPartbookKey, JobVendorsSyncPartbook, bsonNow(), bson.M{})
}

// EnsureSyncJob creates the periodic job on startup when it does not exist.
func (s *Vendors) EnsureSyncJob(ctx context.Context) error {
	return s.st.EnsureJob(ctx, JobVendorsSyncPartbookKey, JobVendorsSyncPartbook, bsonNow())
}

// RunSyncJob is the job handler: it syncs, then schedules the next run after
// interval (0: no periodic run; only manual triggers). When the sync fails
// the runner retries the job with backoff, so nothing is rescheduled.
func (s *Vendors) RunSyncJob(ctx context.Context, interval time.Duration) error {
	if s.pb == nil {
		return nil
	}
	if err := s.SyncPartbook(ctx); err != nil {
		return err
	}
	if interval <= 0 {
		return nil
	}
	return s.st.UpsertJob(ctx, JobVendorsSyncPartbookKey, JobVendorsSyncPartbook, bsonNow().Add(interval), bson.M{})
}

// SyncPartbook updates every linked vendor from its partbook company: name and
// website follow partbook, and a company that was deleted or is no longer a
// supplier deactivates the vendor (the link stays; it is never reactivated
// here). A name that collides with another vendor is skipped and logged. An
// upstream failure stops the run and is returned.
func (s *Vendors) SyncPartbook(ctx context.Context) error {
	if s.pb == nil {
		return ErrPartbookDisabled
	}
	linked, err := s.st.ListLinkedVendors(ctx)
	if err != nil {
		return err
	}
	for _, v := range linked {
		c, err := s.pb.GetCompany(ctx, *v.PartbookCompanyID)
		gone := errors.Is(err, partbook.ErrNotFound)
		if err != nil && !gone {
			return err
		}
		if err := s.syncOne(ctx, v.ID, c, gone); err != nil {
			if errors.Is(err, ErrVersionConflict) {
				slog.Info("partbook sync: vendor changed meanwhile; next run will see it", "vendor", v.ID.Hex())
				continue
			}
			var re *RuleError
			if errors.As(err, &re) {
				slog.Warn("partbook sync: vendor skipped", "vendor", v.ID.Hex(), "code", re.Code, "error", re.Message)
				continue
			}
			return err
		}
	}
	return nil
}

func (s *Vendors) syncOne(ctx context.Context, id bson.ObjectID, c *partbook.Company, gone bool) error {
	return s.st.WithTx(ctx, func(ctx context.Context) error {
		old, err := s.st.GetVendor(ctx, id)
		if err != nil {
			return mapStore(err)
		}
		if old.PartbookCompanyID == nil || (c != nil && c.ID != *old.PartbookCompanyID) {
			return ErrVersionConflict // unlinked or relinked since the list was read
		}
		ev := domain.AuditEvent{Actor: SyncActor, ObjectType: "vendor", ObjectID: id.Hex()}
		var set bson.D
		if gone || !c.IsSupplier {
			if !old.Active {
				return nil
			}
			set = bson.D{{Key: "active", Value: false}}
			ev.Action = "vendor.partbook_deactivated"
			ev.Changes = []domain.AuditChange{{Field: "active", From: true, To: false}}
			if gone {
				ev.Comment = "The partbook company no longer exists."
			} else {
				ev.Comment = "The partbook company is no longer a supplier."
			}
		} else {
			next := &domain.Vendor{ID: id, PartbookCompanyID: old.PartbookCompanyID}
			in := VendorInput{Name: partbookName(c.Name), Aliases: old.Aliases, DefaultCurrency: old.DefaultCurrency,
				Website: partbookWebsite(c.Website), Notes: old.Notes, Active: old.Active}
			if err := s.normalise(in, next); err != nil {
				return Rule("partbook_invalid_company", "partbook's name or website is not usable: %v", err)
			}
			if next.Name == old.Name && next.Website == old.Website {
				return nil
			}
			if err := s.checkKeys(ctx, next); err != nil {
				return err
			}
			set = bson.D{{Key: "name", Value: next.Name}, {Key: "website", Value: next.Website},
				{Key: "aliases", Value: next.Aliases}, {Key: "nameKey", Value: next.NameKey}, {Key: "aliasKeys", Value: next.AliasKeys}}
			ev.Action = "vendor.partbook_synced"
			if next.Name != old.Name {
				ev.Changes = append(ev.Changes, domain.AuditChange{Field: "name", From: old.Name, To: next.Name})
			}
			if next.Website != old.Website {
				ev.Changes = append(ev.Changes, domain.AuditChange{Field: "website", From: old.Website, To: next.Website})
			}
		}
		if _, err := s.st.UpdateVendor(ctx, id, old.Version, set); err != nil {
			return mapVendorErr(err)
		}
		return s.audit.Record(ctx, ev)
	})
}

// partbookName trims a company name to what a vendor name may hold.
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
