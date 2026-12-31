package service

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/shopspring/decimal"
	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/team6083/procurement-hub/server/internal/authz"
	"github.com/team6083/procurement-hub/server/internal/csvio"
	"github.com/team6083/procurement-hub/server/internal/domain"
)

// Why a report row has no final amount. They say nothing about other teams' lines.
const (
	NoteMissingPrice = "line_missing_price"
	NoteNoConversion = "no_conversion"
	// NoteOrderIncomplete: something else on the order is missing, such as another line's price.
	NoteOrderIncomplete = "order_incomplete"
)

// CostReportInput filters the report; dates are YYYY-MM-DD in UTC, both inclusive.
type CostReportInput struct {
	TeamID   bson.ObjectID
	From, To string
}

// CostRow is one placed vendor order line. Its base-currency amounts are the order's own allocation, so the
// rows of all teams add up to what the orders cost.
type CostRow struct {
	TeamID          bson.ObjectID   `json:"teamId"`
	TeamName        string          `json:"teamName"`
	VendorID        bson.ObjectID   `json:"vendorId"`
	VendorName      string          `json:"vendorName"`
	OrderID         bson.ObjectID   `json:"vendorOrderId"`
	OrderNumber     int             `json:"vendorOrderNumber"`
	ExternalOrderNo string          `json:"externalOrderNo"`
	PlacedAt        *time.Time      `json:"placedAt"`
	LineNo          int             `json:"lineNo"`
	Name            string          `json:"name"`
	SKU             string          `json:"sku"`
	Quantity        int             `json:"quantity"`
	UnitsPerPack    int             `json:"unitsPerPack"`
	Currency        string          `json:"currency"`
	UnitPrice       *domain.Decimal `json:"unitPrice"`
	CostBase        *domain.Decimal `json:"costBase"`
	SharedBase      *domain.Decimal `json:"sharedBase"`
	SeparateBase    *domain.Decimal `json:"separateBase"`
	TotalBase       *domain.Decimal `json:"totalBase"`
	Provisional     bool            `json:"provisional"`
	BatchID         *bson.ObjectID  `json:"batchId"`
	BatchNumber     *int            `json:"batchNumber"`
	BatchTitle      string          `json:"batchTitle"`
	ItemSeqNo       *int            `json:"itemSeqNo"`
	Notes           []string        `json:"notes"`
}

// CostReport is the cost of placed vendor orders, one row per line.
type CostReport struct {
	BaseCurrency string    `json:"baseCurrency"`
	Items        []CostRow `json:"items"`
	// TotalBase adds up the rows that have a total; IncompleteRows counts the others.
	TotalBase      domain.Decimal `json:"totalBase"`
	IncompleteRows int            `json:"incompleteRows"`
}

// CostReport lists the lines of placed orders. Purchasers, receivers and system admins see every team;
// everyone else only a team they are a member of.
func (s *VendorOrders) CostReport(ctx context.Context, actor authz.Actor, in CostReportInput) (*CostReport, error) {
	if in.TeamID.IsZero() {
		if !privileged(actor) {
			return nil, Invalid("teamId", "required; you can only query your own teams")
		}
	} else {
		t, err := s.st.GetTeam(ctx, in.TeamID)
		if err != nil {
			return nil, mapStore(err)
		}
		if !actor.CanSeeTeam(t.ID, t.Visibility) {
			return nil, ErrNotFound
		}
		if !privileged(actor) && !actor.IsMember(t.ID) {
			return nil, ErrForbidden
		}
	}
	var from, before time.Time // placedAt in [from, before)
	for _, d := range []struct {
		field, v string
		at       *time.Time
		addDays  int
	}{{"from", in.From, &from, 0}, {"to", in.To, &before, 1}} {
		if d.v == "" {
			continue
		}
		at, err := time.Parse(time.DateOnly, d.v)
		if err != nil {
			return nil, Invalid(d.field, "must be a date (YYYY-MM-DD)")
		}
		*d.at = at.AddDate(0, 0, d.addDays)
	}
	orders, err := s.st.PlacedOrders(ctx, in.TeamID, from, before)
	if err != nil {
		return nil, err
	}
	ids := make([]bson.ObjectID, len(orders))
	for i := range orders {
		ids[i] = orders[i].ID
	}
	lines, err := s.st.LinesByOrders(ctx, ids)
	if err != nil {
		return nil, err
	}
	byOrder := map[bson.ObjectID][]domain.VendorOrderLine{}
	batchIDs, itemIDs := map[bson.ObjectID]bool{}, map[bson.ObjectID]bool{}
	for _, l := range lines {
		if !in.TeamID.IsZero() && l.TeamID != in.TeamID {
			continue
		}
		byOrder[l.VendorOrderID] = append(byOrder[l.VendorOrderID], l)
		if l.BatchID != nil {
			batchIDs[*l.BatchID] = true
		}
		if l.ItemID != nil {
			itemIDs[*l.ItemID] = true
		}
	}
	names, err := s.costReportNames(ctx, sortedIDs(batchIDs), sortedIDs(itemIDs))
	if err != nil {
		return nil, err
	}
	rep := &CostReport{BaseCurrency: s.batches.cur.Base, Items: []CostRow{}}
	total := decimal.Zero
	for i := range orders {
		o := &orders[i]
		for _, l := range byOrder[o.ID] {
			r := CostRow{TeamID: l.TeamID, TeamName: names.teams[l.TeamID], VendorID: o.VendorID, VendorName: names.vendors[o.VendorID],
				OrderID: o.ID, OrderNumber: o.Number, ExternalOrderNo: o.ExternalOrderNo, PlacedAt: o.PlacedAt,
				LineNo: l.LineNo, Name: l.Name, SKU: l.SKU, Quantity: l.Quantity, UnitsPerPack: l.UnitsPerPack, Currency: o.Currency, UnitPrice: l.UnitPrice,
				CostBase: l.CostBase, SharedBase: l.SharedBase, SeparateBase: l.SeparateBase, TotalBase: l.TotalBase,
				Provisional: (l.CostBase != nil && l.CostProvisional) || (l.SeparateBase != nil && l.SeparateProvisional),
				BatchID:     l.BatchID, Notes: costNotes(o, &l)}
			if l.BatchID != nil {
				if b, ok := names.batches[*l.BatchID]; ok {
					r.BatchNumber, r.BatchTitle = b.Number, b.Title
				}
			}
			if l.ItemID != nil {
				if seq, ok := names.items[*l.ItemID]; ok {
					r.ItemSeqNo = &seq
				}
			}
			if l.TotalBase == nil {
				rep.IncompleteRows++
			} else {
				total = total.Add(l.TotalBase.Decimal)
			}
			rep.Items = append(rep.Items, r)
		}
	}
	rep.TotalBase = domain.Decimal{Decimal: total}
	return rep, nil
}

// costNotes says why a line has no total yet.
func costNotes(o *domain.VendorOrder, l *domain.VendorOrderLine) []string {
	notes := []string{}
	if l.TotalBase != nil {
		return notes
	}
	if l.UnitPrice == nil {
		notes = append(notes, NoteMissingPrice)
	}
	other := false
	for _, r := range o.Totals.Incomplete {
		switch {
		case r.Code == domain.IncompleteNoConversion:
			notes = append(notes, NoteNoConversion)
		case r.Code == domain.IncompleteMissingPrice && r.LineNo == l.LineNo:
		default:
			other = true
		}
	}
	if other || len(notes) == 0 {
		notes = append(notes, NoteOrderIncomplete)
	}
	return notes
}

type costReportNames struct {
	teams, vendors map[bson.ObjectID]string
	batches        map[bson.ObjectID]domain.Batch
	items          map[bson.ObjectID]int // seqNo
}

func (s *VendorOrders) costReportNames(ctx context.Context, batchIDs, itemIDs []bson.ObjectID) (*costReportNames, error) {
	n := &costReportNames{teams: map[bson.ObjectID]string{}, vendors: map[bson.ObjectID]string{},
		batches: map[bson.ObjectID]domain.Batch{}, items: map[bson.ObjectID]int{}}
	teams, err := s.st.ListTeams(ctx)
	if err != nil {
		return nil, err
	}
	for _, t := range teams {
		n.teams[t.ID] = t.Name
	}
	vendors, err := s.st.ListVendors(ctx, true)
	if err != nil {
		return nil, err
	}
	for _, v := range vendors {
		n.vendors[v.ID] = v.Name
	}
	batches, err := s.st.BatchesByIDs(ctx, batchIDs)
	if err != nil {
		return nil, err
	}
	for _, b := range batches {
		n.batches[b.ID] = b
	}
	items, err := s.st.ItemsByIDs(ctx, itemIDs)
	if err != nil {
		return nil, err
	}
	for _, it := range items {
		n.items[it.ID] = it.SeqNo
	}
	return n, nil
}

var costReportColumns = []string{"team", "vendor", "vendor_order", "external_order_no", "placed_date", "line_no", "item_name", "sku", "quantity", "units_per_pack", "currency", "unit_price",
	"line_cost", "shared_cost", "separate_cost", "total_cost", "cost_currency", "provisional", "batch_no", "batch_title", "item_no", "notes"}

// CostReportCSV is the report as a download.
func (s *VendorOrders) CostReportCSV(rep *CostReport, in CostReportInput) *csvio.File {
	name := "cost-report"
	for _, d := range []struct{ word, v string }{{"from", in.From}, {"to", in.To}} {
		if d.v != "" {
			name += "-" + d.word + "-" + d.v
		}
	}
	amount := func(d *domain.Decimal, currency string) csvio.Cell {
		if d == nil {
			return ""
		}
		return csvio.Amount(&d.Decimal, s.batches.cur.Digits(currency))
	}
	number := func(n *int) csvio.Cell {
		if n == nil {
			return ""
		}
		return csvio.Int(*n)
	}
	f := &csvio.File{Name: name + ".csv", Header: costReportColumns, Rows: make([][]csvio.Cell, 0, len(rep.Items))}
	for _, r := range rep.Items {
		placed, provisional := "", "no"
		if r.PlacedAt != nil {
			placed = r.PlacedAt.UTC().Format(time.DateOnly)
		}
		if r.Provisional {
			provisional = "yes"
		}
		f.Rows = append(f.Rows, []csvio.Cell{csvio.Text(r.TeamName), csvio.Text(r.VendorName), csvio.Text(fmt.Sprintf("VO-%d", r.OrderNumber)), csvio.Text(r.ExternalOrderNo),
			csvio.Text(placed), csvio.Int(r.LineNo), csvio.Text(r.Name), csvio.Text(r.SKU), csvio.Int(r.Quantity), csvio.Int(r.UnitsPerPack), csvio.Text(r.Currency), amount(r.UnitPrice, r.Currency),
			amount(r.CostBase, rep.BaseCurrency), amount(r.SharedBase, rep.BaseCurrency), amount(r.SeparateBase, rep.BaseCurrency), amount(r.TotalBase, rep.BaseCurrency),
			csvio.Text(rep.BaseCurrency), csvio.Text(provisional), number(r.BatchNumber), csvio.Text(r.BatchTitle), number(r.ItemSeqNo), csvio.Text(strings.Join(r.Notes, "; "))})
	}
	return f
}
