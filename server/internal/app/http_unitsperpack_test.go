package app

import (
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// packFixture has one item of 30 ready to purchase.
type packFixture struct {
	*world
	buyer, recv, vendorID, batchID, itemID string
}

func setupPacks(t *testing.T) *packFixture {
	w := setup(t)
	f := &packFixture{world: w, buyer: w.userWithRoles(t, "buyer", false, []string{"purchaser"}), recv: w.userWithRoles(t, "recv", false, []string{"receiver"})}
	f.vendorID = w.do(t, call{token: f.buyer, method: "POST", path: "/api/v1/vendors", body: map[string]any{
		"name": "WCP", "aliases": []string{}, "defaultCurrency": "USD"}}).expect(201).String("id")
	body := itemBody("screw")
	body["quantity"] = 30
	batchID, items := w.confirmedItems(t, "Round 1", body)
	f.batchID, f.itemID = batchID, items[0]
	return f
}

// draft makes a draft order with one line for the item, 5 USD a line unit.
func (f *packFixture) draft(t *testing.T, quantity, unitsPerPack int) *result {
	t.Helper()
	o := f.do(t, call{token: f.buyer, method: "POST", path: "/api/v1/vendor-orders", body: map[string]any{"vendorId": f.vendorID}}).expect(201)
	return f.do(t, call{token: f.buyer, method: "POST", path: f.path("/vendor-orders/{}", o.String("id")) + "/lines", ifMatch: o.ETag(), body: map[string]any{
		"itemId": f.itemID, "quantity": quantity, "unitsPerPack": unitsPerPack, "unitPrice": "5"}}).expect(201)
}

func (f *packFixture) act(t *testing.T, o *result, action string, body any) *result {
	t.Helper()
	return f.do(t, call{token: f.buyer, method: "POST", path: f.path("/vendor-orders/{}", o.String("id")) + "/" + action, ifMatch: o.ETag(), body: body}).expect(200)
}

func (f *packFixture) putLine(t *testing.T, o *result, changes map[string]any) *result {
	t.Helper()
	l := lineOf(o, 0)
	return f.do(t, call{token: f.buyer, method: "PUT", path: f.path("/vendor-order-lines/{}", l["id"].(string)), ifMatch: o.ETag(), body: lineBody(l, changes)})
}

func wantFields(t *testing.T, what string, got, want map[string]any) {
	t.Helper()
	for k, v := range want {
		if n, ok := v.(int); ok {
			v = float64(n)
		}
		if got[k] != v {
			t.Errorf("%s: %s = %v, want %v", what, k, got[k], v)
		}
	}
}

func (f *packFixture) wantItem(t *testing.T, what string, want map[string]any) {
	t.Helper()
	wantFields(t, what, f.item(t, f.batchID, f.itemID), want)
}

// One pack of 30 covers an item of 30; the order, its costs and receiving keep counting packs.
func TestHTTPUnitsPerPack(t *testing.T) {
	f := setupPacks(t)
	o := f.draft(t, 1, 30)
	f.wantItem(t, "draft", map[string]any{"plannedQuantity": 30, "toPurchaseQuantity": 0, "orderedQuantity": 0})
	wantFields(t, "line", lineOf(o, 0), map[string]any{"quantity": 1, "unitsPerPack": 30, "expectedQuantity": 1, "lineC": "5"})

	o = f.act(t, o, "place", nil)
	f.wantItem(t, "placed", map[string]any{"orderedQuantity": 30, "receivedQuantity": 0, "fulfillment": "ordered"})
	linked := f.item(t, f.batchID, f.itemID)["lines"].([]any)[0].(map[string]any)
	wantFields(t, "linked line", linked, map[string]any{"quantity": 1, "unitsPerPack": 30, "itemQuantity": 30, "receivedQuantity": 0})
	rows := f.do(t, call{token: f.buyer, method: "GET", path: "/api/v1/reports/costs?format=csv"}).expect(200).csvRows(t)
	if len(rows) != 1 || rows[0]["quantity"] != "1" || rows[0]["units_per_pack"] != "30" || rows[0]["line_cost"] != "5.00" || rows[0]["total_cost"] != "5.00" {
		t.Errorf("cost report = %v", rows)
	}

	// Fixed once placed, also when a client leaves the field out (which means 1); other edits still work.
	f.putLine(t, o, map[string]any{"unitsPerPack": 15}).expect(409, "invalid_transition")
	f.putLine(t, o, nil).expect(409, "invalid_transition")
	f.putLine(t, o, map[string]any{"unitsPerPack": 30, "unitPrice": "6"}).expect(200)

	cands := f.do(t, call{token: f.recv, method: "GET", path: "/api/v1/purchasing/match-candidates?name=screw"}).expect(200).Items()
	if len(cands) != 1 {
		t.Fatalf("candidates = %v", cands)
	}
	wantFields(t, "candidate", cands[0].(map[string]any), map[string]any{"quantity": 1, "capacity": 1, "unitsPerPack": 30})
	d := f.do(t, call{token: f.recv, method: "POST", path: "/api/v1/deliveries", body: map[string]any{"lines": []map[string]any{{"name": "screw", "goodQuantity": 1,
		"matches": []map[string]any{{"vendorOrderLineId": lineOf(o, 0)["id"], "goodQuantity": 1, "problemQuantity": 0}}}}}}).expect(201)
	match := d.JSON()["lines"].([]any)[0].(map[string]any)["matches"].([]any)[0].(map[string]any)
	wantFields(t, "match", match, map[string]any{"goodQuantity": 1, "unitsPerPack": 30})
	f.wantItem(t, "received", map[string]any{"receivedQuantity": 30, "fulfillment": "received"})
}

// The pack size of a draft line is editable and moves the item's planned quantity.
func TestHTTPUnitsPerPackDraft(t *testing.T) {
	f := setupPacks(t)
	o := f.draft(t, 1, 50) // more than requested
	f.wantItem(t, "1 x 50", map[string]any{"plannedQuantity": 50, "toPurchaseQuantity": 0})
	version := f.itemVersion(t, f.batchID, f.itemID)
	for _, n := range []int{0, 1_000_001} {
		bad := f.do(t, call{token: f.buyer, method: "PUT", path: f.path("/vendor-order-lines/{}", lineOf(o, 0)["id"].(string)), ifMatch: o.ETag(),
			body: lineBody(lineOf(o, 0), map[string]any{"unitsPerPack": n}), skipRequestValidation: true}).expect(400, "invalid_request")
		if c := bad.fieldCodes()["unitsPerPack"]; c != "out_of_range" {
			t.Errorf("unitsPerPack %d: code = %q", n, c)
		}
	}
	o = f.putLine(t, o, map[string]any{"unitsPerPack": 20}).expect(200)
	f.wantItem(t, "1 x 20", map[string]any{"plannedQuantity": 20, "toPurchaseQuantity": 10})
	if v := f.itemVersion(t, f.batchID, f.itemID); v <= version {
		t.Errorf("item version = %d, was %d", v, version)
	}
	wantFields(t, "line", lineOf(o, 0), map[string]any{"lineC": "5"})

	second := f.draft(t, 10, 1)
	f.wantItem(t, "1 x 20 and 10 x 1", map[string]any{"plannedQuantity": 30, "toPurchaseQuantity": 0})
	f.act(t, second, "cancel", map[string]any{"reason": "x"})
	f.wantItem(t, "second cancelled", map[string]any{"plannedQuantity": 20, "toPurchaseQuantity": 10})

	o = f.act(t, f.act(t, o, "place", nil), "unplace", map[string]any{"reason": "x"})
	f.putLine(t, o, nil).expect(200) // omitted: 1
	f.wantItem(t, "1 x 1", map[string]any{"plannedQuantity": 1, "toPurchaseQuantity": 29})
}

// A damaged pack counts as one on the line and as 30 on the item.
func TestHTTPUnitsPerPackProblem(t *testing.T) {
	f := setupPacks(t)
	o := f.act(t, f.draft(t, 2, 30), "place", nil)
	f.do(t, call{token: f.recv, method: "POST", path: "/api/v1/deliveries", body: map[string]any{"lines": []map[string]any{{"name": "screw", "goodQuantity": 1,
		"problemQuantity": 1, "problemType": "damaged",
		"matches": []map[string]any{{"vendorOrderLineId": lineOf(o, 0)["id"], "goodQuantity": 1, "problemQuantity": 1}}}}}}).expect(201)
	f.wantItem(t, "one pack damaged", map[string]any{"orderedQuantity": 60, "receivedQuantity": 30, "fulfillment": "partially_received"})

	pr := f.do(t, call{token: f.buyer, method: "GET", path: "/api/v1/problems?status=open"}).expect(200).Items()[0].(map[string]any)
	pp := f.path("/problems/{}", pr["id"].(string))
	r := f.do(t, call{token: f.buyer, method: "POST", path: pp + "/resolve", ifMatch: `"` + itoa(int(pr["version"].(float64))) + `"`, body: map[string]any{"action": "accept"}}).expect(200)
	f.wantItem(t, "accepted", map[string]any{"receivedQuantity": 60, "fulfillment": "received"})
	r = f.do(t, call{token: f.buyer, method: "POST", path: pp + "/unresolve", ifMatch: r.ETag(), body: map[string]any{"reason": "x"}}).expect(200)
	f.do(t, call{token: f.buyer, method: "POST", path: pp + "/resolve", ifMatch: r.ETag(), body: map[string]any{"action": "return_no_replace"}}).expect(200)
	f.wantItem(t, "returned", map[string]any{"receivedQuantity": 30, "fulfillment": "received"})
	o = f.do(t, call{token: f.buyer, method: "GET", path: f.path("/vendor-orders/{}", o.String("id"))}).expect(200)
	wantFields(t, "line", lineOf(o, 0), map[string]any{"quantity": 2, "returnedQuantity": 1, "expectedQuantity": 1, "receivedQuantity": 1, "lineC": "10"})
}

// A line that an older version stored without a pack size counts as 1 and stays editable once placed.
func TestHTTPUnitsPerPackMissing(t *testing.T) {
	f := setupPacks(t)
	o := f.act(t, f.draft(t, 30, 1), "place", nil)
	res, err := f.st.DB.Collection("vendorOrderLines").UpdateMany(t.Context(), bson.D{},
		bson.D{{Key: "$unset", Value: bson.D{{Key: "unitsPerPack", Value: ""}}}})
	if err != nil || res.ModifiedCount != 1 {
		t.Fatalf("unset: %v, %v", res, err)
	}
	o = f.putLine(t, o, map[string]any{"unitPrice": "6"}).expect(200)
	wantFields(t, "line", lineOf(o, 0), map[string]any{"quantity": 30, "unitsPerPack": 1})
	f.wantItem(t, "recomputed", map[string]any{"plannedQuantity": 30, "orderedQuantity": 30, "toPurchaseQuantity": 0, "fulfillment": "ordered"})
	linked := f.item(t, f.batchID, f.itemID)["lines"].([]any)[0].(map[string]any)
	wantFields(t, "linked line", linked, map[string]any{"unitsPerPack": 1, "itemQuantity": 30})
}
