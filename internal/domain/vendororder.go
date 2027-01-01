package domain

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// OrderStatus is the status of a vendor order.
type OrderStatus string

const (
	OrderDraft     OrderStatus = "draft"
	OrderPlaced    OrderStatus = "placed"
	OrderCancelled OrderStatus = "cancelled"
)

// Cancellation records why a draft order was cancelled.
type Cancellation struct {
	Reason string        `bson:"reason" json:"reason"`
	By     bson.ObjectID `bson:"by" json:"by"`
	At     time.Time     `bson:"at" json:"at"`
}

// OrderTotals is the computed money summary of an order.
type OrderTotals struct {
	LinesC    *Decimal `bson:"linesC" json:"linesC"`
	CheckoutC *Decimal `bson:"checkoutC" json:"checkoutC"`
	OriginalC *Decimal `bson:"originalC" json:"originalC"`
	Factor    *Decimal `bson:"factor" json:"factor"`
	// FactorProvisional is true when the factor came from a reference rate.
	FactorProvisional bool     `bson:"factorProvisional" json:"factorProvisional"`
	TargetBase        *Decimal `bson:"targetBase" json:"targetBase"`
	// SharedBase sums the lines' sharedBase; computed when the order is read, not stored.
	SharedBase   *Decimal     `bson:"-" json:"sharedBase"`
	SeparateBase *Decimal     `bson:"separateBase" json:"separateBase"`
	NetBase      *Decimal     `bson:"netBase" json:"netBase"`
	Provisional  bool         `bson:"provisional" json:"provisional"`
	Incomplete   []Incomplete `bson:"incomplete" json:"incomplete"`
}

// VendorOrder is a purchase at one vendor.
type VendorOrder struct {
	ID                bson.ObjectID   `bson:"_id,omitempty" json:"id"`
	Number            int             `bson:"number" json:"number"`
	VendorID          bson.ObjectID   `bson:"vendorId" json:"vendorId"`
	Currency          string          `bson:"currency" json:"currency"`
	Status            OrderStatus     `bson:"status" json:"status"`
	OwnerIDs          []bson.ObjectID `bson:"ownerIds" json:"-"`
	BuyerIDs          []bson.ObjectID `bson:"buyerIds" json:"-"`
	ExternalOrderNo   string          `bson:"externalOrderNo" json:"externalOrderNo"`
	PlacedAt          *time.Time      `bson:"placedAt" json:"placedAt"`
	PlacedBy          *bson.ObjectID  `bson:"placedBy" json:"placedBy"`
	ChargedAmountBase *Decimal        `bson:"chargedAmountBase" json:"chargedAmountBase"`
	ExpectedDelivery  string          `bson:"expectedDeliveryDate" json:"expectedDeliveryDate"` // YYYY-MM-DD or empty
	PaymentNote       string          `bson:"paymentNote" json:"paymentNote"`
	TeamIDs           []bson.ObjectID `bson:"teamIds" json:"teamIds"`
	BatchIDs          []bson.ObjectID `bson:"batchIds" json:"batchIds"`
	Totals            OrderTotals     `bson:"totals" json:"totals"`
	ReceivingState    *string         `bson:"receivingState" json:"receivingState"`
	AccountingState   *string         `bson:"accountingState" json:"accountingState"`
	Completed         *bool           `bson:"completed" json:"completed"`
	Cancellation      *Cancellation   `bson:"cancellation" json:"cancellation"`
	LineCounter       int             `bson:"lineCounter" json:"-"`
	CreatedBy         bson.ObjectID   `bson:"createdBy" json:"createdBy"`
	CreatedAt         time.Time       `bson:"createdAt" json:"createdAt"`
	UpdatedAt         time.Time       `bson:"updatedAt" json:"updatedAt"`
	Version           int64           `bson:"version" json:"version"`
}

// Closure is a purchaser's manual closing of a line's remaining quantity.
type Closure struct {
	Type          LineStatus     `bson:"type" json:"type"` // short_accepted | not_obtained
	Reason        string         `bson:"reason" json:"reason"`
	RefundEntryID *bson.ObjectID `bson:"refundEntryId" json:"refundEntryId"`
	By            bson.ObjectID  `bson:"by" json:"by"`
	At            time.Time      `bson:"at" json:"at"`
}

// VendorOrderLine is one purchased line. Version is internal.
type VendorOrderLine struct {
	ID            bson.ObjectID  `bson:"_id,omitempty" json:"id"`
	VendorOrderID bson.ObjectID  `bson:"vendorOrderId" json:"vendorOrderId"`
	LineNo        int            `bson:"lineNo" json:"lineNo"`
	TeamID        bson.ObjectID  `bson:"teamId" json:"teamId"`
	ItemID        *bson.ObjectID `bson:"itemId" json:"itemId"`
	BatchID       *bson.ObjectID `bson:"batchId" json:"batchId"`
	Name          string         `bson:"name" json:"name"`
	SKU           string         `bson:"sku" json:"sku"`
	Quantity      int            `bson:"quantity" json:"quantity"`
	// UnitsPerPack is how many item units one line unit contains (at least 1). Every quantity and amount of
	// the line stays in line units; only the linked item's computed quantities are converted.
	UnitsPerPack   int        `bson:"unitsPerPack" json:"unitsPerPack"`
	UnitPrice      *Decimal   `bson:"unitPrice" json:"unitPrice"`
	ReturnedQty    int        `bson:"returnedQuantity" json:"returnedQuantity"`
	ExpectedQty    int        `bson:"expectedQuantity" json:"expectedQuantity"`
	ReceivedQty    int        `bson:"receivedQuantity" json:"receivedQuantity"`
	OpenProblemQty int        `bson:"openProblemQuantity" json:"openProblemQuantity"`
	Closure        *Closure   `bson:"closure" json:"closure"`
	Status         LineStatus `bson:"status" json:"status"`
	// LineC is quantity x unitPrice in the order currency, exact; nil without a unit price.
	LineC        *Decimal `bson:"lineC" json:"lineC"`
	CostBase     *Decimal `bson:"costBase" json:"costBase"`
	SharedBase   *Decimal `bson:"sharedBase" json:"sharedBase"`
	SeparateBase *Decimal `bson:"separateBase" json:"separateBase"`
	TotalBase    *Decimal `bson:"totalBase" json:"totalBase"`
	// CostProvisional: costBase and sharedBase use a conversion factor from a reference rate.
	CostProvisional bool `bson:"costProvisional" json:"costProvisional"`
	// SeparateProvisional: a separate entry allocated to the line uses a reference rate.
	SeparateProvisional bool      `bson:"separateProvisional" json:"separateProvisional"`
	InternalVersion     int64     `bson:"version" json:"-"`
	CreatedAt           time.Time `bson:"createdAt" json:"createdAt"`
	UpdatedAt           time.Time `bson:"updatedAt" json:"updatedAt"`
}

// MaxUnitsPerPack bounds the pack size a client may set.
const MaxUnitsPerPack = 1_000_000

// UnmarshalBSON reads a line stored without a pack size as 1. Migration 0004 sets it on the lines that existed
// then, but a version from before the field (during a rolling update or after a rollback) still adds lines without it.
func (l *VendorOrderLine) UnmarshalBSON(data []byte) error {
	type plain VendorOrderLine // without this method
	var p plain
	if err := bson.Unmarshal(data, &p); err != nil {
		return err
	}
	if p.UnitsPerPack == 0 {
		p.UnitsPerPack = 1
	}
	*l = VendorOrderLine(p)
	return nil
}

// ItemQuantity is the ordered quantity in the linked item's unit.
func (l *VendorOrderLine) ItemQuantity() int { return l.Quantity * l.UnitsPerPack }

// ItemReceived is the received quantity in the linked item's unit.
func (l *VendorOrderLine) ItemReceived() int { return l.ReceivedQty * l.UnitsPerPack }

// Void marks a record as voided (undone); records are never deleted.
type Void struct {
	Reason string        `bson:"reason" json:"reason"`
	By     bson.ObjectID `bson:"by" json:"by"`
	At     time.Time     `bson:"at" json:"at"`
}

// LineStatusInput is what the line status derivation needs.
type LineStatusInput struct {
	Order       OrderStatus
	Closure     *Closure
	Quantity    int
	ReturnedQty int
	ReceivedQty int
	OpenProblem int
}

// DeriveLineStatus returns the first status whose condition holds, checked top-down.
func DeriveLineStatus(in LineStatusInput) LineStatus {
	expected := in.Quantity - in.ReturnedQty
	switch {
	case in.Order == OrderCancelled:
		return LineCancelled
	case in.Order == OrderDraft:
		return LineDraft
	case in.Closure != nil:
		return in.Closure.Type
	case expected <= 0 && in.OpenProblem == 0:
		return LineNotObtained
	case in.ReceivedQty >= expected && in.OpenProblem == 0:
		return LineReceived
	case in.ReceivedQty > 0:
		return LinePartiallyReceived
	}
	return LineOrdered
}

// ---- delivery records the line quantities are derived from ----

// Problem types and resolution actions.
const (
	ProblemDamaged   = "damaged"
	ProblemWrongItem = "wrong_item"

	ResolveExchange        = "exchange"
	ResolveReturnNoReplace = "return_no_replace"
	ResolveAccept          = "accept"
)

// DeliveryMatch assigns part of a delivery line to a vendor order line.
type DeliveryMatch struct {
	ID                bson.ObjectID `bson:"_id,omitempty" json:"id"`
	DeliveryLineID    bson.ObjectID `bson:"deliveryLineId" json:"deliveryLineId"`
	DeliveryID        bson.ObjectID `bson:"deliveryId" json:"deliveryId"`
	VendorOrderLineID bson.ObjectID `bson:"vendorOrderLineId" json:"vendorOrderLineId"`
	GoodQuantity      int           `bson:"goodQuantity" json:"goodQuantity"`
	ProblemQuantity   int           `bson:"problemQuantity" json:"problemQuantity"`
	Voided            *Void         `bson:"voided" json:"voided"`
	CreatedBy         bson.ObjectID `bson:"createdBy" json:"createdBy"`
	CreatedAt         time.Time     `bson:"createdAt" json:"createdAt"`
	UpdatedAt         time.Time     `bson:"updatedAt" json:"updatedAt"`
	Version           int64         `bson:"version" json:"version"`
}

// Resolution is how a purchaser settled a line problem.
type Resolution struct {
	Action        string         `bson:"action" json:"action"`
	RefundEntryID *bson.ObjectID `bson:"refundEntryId" json:"refundEntryId"`
	Note          string         `bson:"note" json:"note"`
	By            bson.ObjectID  `bson:"by" json:"by"`
	At            time.Time      `bson:"at" json:"at"`
}

// LineProblem is a damaged or wrong delivered quantity on a line.
type LineProblem struct {
	ID                bson.ObjectID  `bson:"_id,omitempty" json:"id"`
	VendorOrderLineID bson.ObjectID  `bson:"vendorOrderLineId" json:"vendorOrderLineId"`
	DeliveryMatchID   *bson.ObjectID `bson:"deliveryMatchId" json:"deliveryMatchId"`
	Quantity          int            `bson:"quantity" json:"quantity"`
	Type              string         `bson:"type" json:"type"`
	Note              string         `bson:"note" json:"note"`
	Resolution        *Resolution    `bson:"resolution" json:"resolution"`
	Voided            *Void          `bson:"voided" json:"voided"`
	CreatedAt         time.Time      `bson:"createdAt" json:"createdAt"`
	UpdatedAt         time.Time      `bson:"updatedAt" json:"updatedAt"`
	Version           int64          `bson:"version" json:"version"`
}

// LineQuantities are the computed quantity fields of a line.
type LineQuantities struct{ Received, OpenProblem, Returned int }

// ComputeQuantities derives a line's quantities from its non-voided matches
// and problems; exchange-resolved problems count in none of them.
func ComputeQuantities(matches []DeliveryMatch, problems []LineProblem) LineQuantities {
	var q LineQuantities
	for _, m := range matches {
		if m.Voided == nil {
			q.Received += m.GoodQuantity
		}
	}
	for _, p := range problems {
		if p.Voided != nil {
			continue
		}
		switch {
		case p.Resolution == nil:
			q.OpenProblem += p.Quantity
		case p.Resolution.Action == ResolveAccept:
			q.Received += p.Quantity
		case p.Resolution.Action == ResolveReturnNoReplace:
			q.Returned += p.Quantity
		}
	}
	return q
}

// Order progress values.
const (
	ReceivingNone    = "none"
	ReceivingPartial = "partial"
	ReceivingClosed  = "closed"

	AccountingIncomplete  = "incomplete"
	AccountingProvisional = "provisional"
	AccountingFinal       = "final"
)

// OrderProgress is the computed progress of a placed order; all nil for drafts
// and cancelled orders.
type OrderProgress struct {
	Receiving  *string
	Accounting *string
	Completed  *bool
}

// DeriveOrderProgress computes receivingState, accountingState and completed
// from the line statuses and the order totals.
func DeriveOrderProgress(order OrderStatus, lines []LineStatus, t OrderTotals) OrderProgress {
	if order != OrderPlaced {
		return OrderProgress{}
	}
	closed, started := 0, false
	for _, st := range lines {
		switch st {
		case LineReceived, LineShortAccepted, LineNotObtained:
			closed++
			started = true
		case LinePartiallyReceived:
			started = true
		}
	}
	recv := ReceivingPartial
	switch {
	case closed == len(lines) && closed > 0:
		recv = ReceivingClosed
	case !started || len(lines) == 0:
		recv = ReceivingNone
	}
	acc := AccountingFinal
	switch {
	case len(t.Incomplete) > 0:
		acc = AccountingIncomplete
	case t.Provisional:
		acc = AccountingProvisional
	}
	done := recv == ReceivingClosed && acc == AccountingFinal
	return OrderProgress{Receiving: &recv, Accounting: &acc, Completed: &done}
}
