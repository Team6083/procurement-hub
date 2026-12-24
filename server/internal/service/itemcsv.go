package service

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/shopspring/decimal"
	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/team6083/procurement-hub/server/internal/authz"
	"github.com/team6083/procurement-hub/server/internal/csvio"
	"github.com/team6083/procurement-hub/server/internal/domain"
)

// MaxImportRows is how many items one CSV file may hold.
const MaxImportRows = 1000

// ErrImportTooLarge is a CSV file with more than MaxImportRows rows.
var ErrImportTooLarge = errors.New("too many rows")

// importColumns are the columns of an item import, in template order.
var importColumns = []string{"subgroup", "name", "vendor", "sku", "quantity", "unit_price", "currency", "priority", "purpose", "notes", "product_url", "needed_by"}

// importRequired are the columns the file must have.
var importRequired = []string{"name", "quantity", "unit_price"}

// importColumnOf maps an item field to its import column.
var importColumnOf = map[string]string{"subgroupId": "subgroup", "vendorName": "vendor", "estimatedUnitPrice": "unit_price", "productUrl": "product_url", "neededBy": "needed_by"}

// ImportError is one problem in an import file; Row 1 is the header.
type ImportError struct {
	Row     int    `json:"row"`
	Column  string `json:"column"` // empty when the whole row or file is meant
	Code    string `json:"code"`   // a FieldError code
	Message string `json:"message"`
}

// ImportResult is the outcome of a valid import or dry run.
type ImportResult struct {
	Rows    int `json:"rows"`
	Created int `json:"created"`
	// UnmatchedVendors are the typed vendors that match no vendor of the list.
	UnmatchedVendors []string `json:"unmatchedVendors"`
}

func importInvalid(errs []ImportError) error {
	e := Rule("import_invalid", "The file has errors; nothing was imported.")
	e.Details = map[string]any{"errors": errs}
	return e
}

var plainAmount = regexp.MustCompile(`^-?[0-9]{1,20}(\.[0-9]{1,10})?$`)

// Import creates one item per CSV row, all or nothing, for whoever may add items to the batch.
// A dry run only validates.
func (s *Items) Import(ctx context.Context, actor authz.Actor, batchID bson.ObjectID, data []byte, dryRun bool) (*ImportResult, error) {
	b, t, err := s.addable(ctx, actor, batchID)
	if err != nil {
		return nil, err
	}
	header, rows, err := csvio.Read(data, MaxImportRows)
	var se *csvio.SyntaxError
	switch {
	case errors.Is(err, csvio.ErrTooManyRows):
		return nil, ErrImportTooLarge
	case errors.As(err, &se):
		return nil, importInvalid([]ImportError{{Row: se.Row, Code: CodeInvalid, Message: se.Msg}})
	case err != nil:
		return nil, err
	}
	if errs := checkImportHeader(header); len(errs) > 0 {
		return nil, importInvalid(errs)
	}
	if len(rows) == 0 {
		return nil, importInvalid([]ImportError{{Row: 2, Code: CodeRequired, Message: "The file has no items."}})
	}
	vendors, err := s.st.ListVendors(ctx, false)
	if err != nil {
		return nil, err
	}
	subgroup := s.defaultSubgroup(ctx, actor, t)
	res := &ImportResult{Rows: len(rows), UnmatchedVendors: []string{}}
	var errs []ImportError
	items := make([]*domain.Item, 0, len(rows))
	for _, r := range rows {
		in, rowErrs := s.importRow(r, t, actor, subgroup)
		if len(rowErrs) > 0 {
			errs = append(errs, rowErrs...)
			continue
		}
		if v := matchVendor(vendors, in.VendorName); v != nil {
			id := v.ID
			in.VendorID, in.VendorName = &id, v.Name
		} else if in.VendorName != "" && !slices.Contains(res.UnmatchedVendors, in.VendorName) {
			res.UnmatchedVendors = append(res.UnmatchedVendors, in.VendorName)
		}
		items = append(items, newItem(b, actor, in))
	}
	if len(errs) > 0 {
		return nil, importInvalid(errs)
	}
	if dryRun {
		return res, s.checkItemLimit(ctx, b.ID, len(items))
	}
	if err := s.insert(ctx, actor, b, t, items); err != nil {
		return nil, err
	}
	res.Created = len(items)
	return res, nil
}

func checkImportHeader(header []string) []ImportError {
	var errs []ImportError
	seen := map[string]bool{}
	for _, h := range header {
		switch {
		case h == "":
			continue // a blank trailing column; text below it is reported per row
		case !slices.Contains(importColumns, h):
			errs = append(errs, ImportError{Row: 1, Column: h, Code: CodeUnknownField, Message: "Unknown column."})
		case seen[h]:
			errs = append(errs, ImportError{Row: 1, Column: h, Code: CodeDuplicate, Message: "The column appears twice."})
		}
		seen[h] = true
	}
	for _, h := range importRequired {
		if !seen[h] {
			errs = append(errs, ImportError{Row: 1, Column: h, Code: CodeRequired, Message: "The column is missing."})
		}
	}
	return errs
}

// importRow turns a row into item input. An empty cell means: the caller's default subgroup, the base
// currency, or the priority a new item starts with.
func (s *Items) importRow(r csvio.Row, t *domain.Team, actor authz.Actor, subgroup string) (ItemInput, []ImportError) {
	var errs []ImportError
	bad := map[string]bool{}
	add := func(column, code, msg string) {
		if column != "" && bad[column] {
			return // one error per cell
		}
		bad[column] = true
		errs = append(errs, ImportError{Row: r.Number, Column: column, Code: code, Message: msg})
	}
	c := r.Cells
	if r.Extra || c[""] != "" {
		add("", CodeInvalid, "The row has text outside the named columns.")
	}
	in := ItemInput{SubgroupID: subgroup, Name: c["name"], VendorName: c["vendor"], SKU: c["sku"], Quantity: 1, Priority: domain.DefaultPriority(t.EnabledPriorities),
		Purpose: c["purpose"], Notes: c["notes"], ProductURL: c["product_url"]}
	if v := c["subgroup"]; v != "" {
		if in.SubgroupID = domain.ResolveSubgroup(t.Subgroups, v); in.SubgroupID == "" {
			add("subgroup", CodeNotFound, "unknown or inactive subgroup")
		}
	}
	if len([]rune(in.VendorName)) > 200 {
		add("vendor", CodeTooLong, "at most 200 characters")
	}
	if v := c["quantity"]; v == "" {
		add("quantity", CodeRequired, "required")
	} else if n, err := strconv.ParseInt(v, 10, 32); err != nil {
		add("quantity", CodeInvalid, "must be a whole number")
	} else {
		in.Quantity = int(n)
	}
	if in.EstimatedUnitPrice.Currency = strings.ToUpper(c["currency"]); in.EstimatedUnitPrice.Currency == "" {
		in.EstimatedUnitPrice.Currency = s.batches.cur.Base
	} else if !slices.Contains(s.batches.supported, in.EstimatedUnitPrice.Currency) {
		add("currency", CodeInvalid, "unsupported currency")
		bad["unit_price"] = true
	}
	if v := c["unit_price"]; v == "" {
		add("unit_price", CodeRequired, "required")
	} else if !plainAmount.MatchString(v) {
		add("unit_price", CodeInvalid, "must be a number without a thousands separator or currency sign")
	} else if d, err := domain.NewDecimal(v); err == nil {
		in.EstimatedUnitPrice.Amount = d
	}
	if v := strings.TrimPrefix(strings.ToUpper(c["priority"]), "P"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			add("priority", CodeInvalid, "must be between 1 and 5")
		} else {
			in.Priority = n
		}
	}
	if v := c["needed_by"]; v != "" {
		in.NeededBy = &v
	}
	var ve *ValidationError
	if err := s.validate(in, t, actor, nil); errors.As(err, &ve) {
		for _, f := range ve.Fields {
			column := importColumnOf[f.Field]
			if column == "" {
				column = f.Field
			}
			add(column, f.Code, f.Message)
		}
	}
	return in, errs
}

// ImportTemplate is an empty import file: the columns and nothing else.
func (s *Items) ImportTemplate(ctx context.Context, actor authz.Actor, batchID bson.ObjectID) (*csvio.File, error) {
	if _, _, err := s.batches.load(ctx, actor, batchID); err != nil {
		return nil, err
	}
	return &csvio.File{Name: "items-template.csv", Header: importColumns}, nil
}

var exportColumns = []string{"seq_no", "status", "subgroup", "name", "vendor", "sku", "quantity", "unit_price", "currency", "estimated_amount", "priority", "purpose", "notes", "product_url",
	"needed_by", "requester", "created_at", "reviewed_by", "reviewed_at", "review_comment", "resubmit_note", "fulfillment", "ordered_quantity", "received_quantity",
	"unpurchasable_reason", "external_reason", "actual_cost", "actual_cost_currency"}

// Export lists every item of a batch, withdrawn ones included, for whoever can read the whole batch.
func (s *Items) Export(ctx context.Context, actor authz.Actor, batchID bson.ObjectID) (*csvio.File, error) {
	b, t, err := s.batches.load(ctx, actor, batchID)
	if err != nil {
		return nil, err
	}
	items, err := s.st.ListItems(ctx, b.ID)
	if err != nil {
		return nil, err
	}
	ids := map[bson.ObjectID]bool{}
	for i := range items {
		ids[items[i].RequesterID] = true
		if items[i].Review != nil {
			ids[items[i].Review.By] = true
		}
	}
	users, err := s.st.UsersByIDs(ctx, sortedIDs(ids))
	if err != nil {
		return nil, err
	}
	subgroups := map[string]string{}
	for _, g := range t.Subgroups {
		subgroups[g.ID] = g.Name
	}
	cur := s.batches.cur
	stamp := func(at time.Time) csvio.Cell { return csvio.Cell(at.UTC().Format(time.RFC3339)) }
	f := &csvio.File{Name: fmt.Sprintf("batch-%d-%s.csv", b.Number, b.Title), Header: exportColumns, Rows: make([][]csvio.Cell, 0, len(items))}
	for i := range items {
		it := &items[i]
		price := it.EstimatedUnitPrice
		digits := cur.Digits(price.Currency)
		total := price.Amount.Mul(decimal.NewFromInt(int64(it.Quantity)))
		var reviewer, reviewedAt, comment, fulfillment, unpurchasable, external, cost, costCurrency csvio.Cell
		if r := it.Review; r != nil {
			reviewer, reviewedAt, comment = csvio.Text(personName(users[r.By], r.By)), stamp(r.At), csvio.Text(r.Comment)
		}
		if it.Fulfillment != nil {
			fulfillment = csvio.Text(string(*it.Fulfillment))
		}
		if it.Unpurchasable != nil {
			unpurchasable = csvio.Text(it.Unpurchasable.Reason)
		}
		if it.External != nil {
			external = csvio.Text(it.External.Reason)
		}
		if it.CostBase != nil {
			cost, costCurrency = csvio.Amount(&it.CostBase.Decimal, cur.Digits(cur.Base)), csvio.Text(cur.Base)
		}
		f.Rows = append(f.Rows, []csvio.Cell{csvio.Int(it.SeqNo), csvio.Text(string(it.Status)), csvio.Text(subgroups[it.SubgroupID]), csvio.Text(it.Name), csvio.Text(it.VendorName), csvio.Text(it.SKU),
			csvio.Int(it.Quantity), csvio.Amount(&price.Amount.Decimal, digits), csvio.Text(price.Currency), csvio.Amount(&total, digits),
			csvio.Int(it.Priority), csvio.Text(it.Purpose), csvio.Text(it.Notes), csvio.Text(it.ProductURL),
			csvio.Text(dateText(it.NeededBy)), csvio.Text(personName(users[it.RequesterID], it.RequesterID)), stamp(it.CreatedAt), reviewer, reviewedAt, comment, csvio.Text(it.ResubmitNote),
			fulfillment, csvio.Int(it.OrderedQuantity), csvio.Int(it.ReceivedQuantity), unpurchasable, external, cost, costCurrency})
	}
	return f, nil
}
