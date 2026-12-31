package app

import (
	"context"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// buyerWorld is a world with a purchaser, a vendor, a second team, and the outsider (no role, no team) as the buyer to be.
type buyerWorld struct {
	*world
	pur, purID, buyerID, vendorID, betaID string
}

func setupBuyers(t *testing.T) *buyerWorld {
	t.Helper()
	w := &buyerWorld{world: setup(t)}
	w.pur = w.userWithRoles(t, "pur", false, []string{"purchaser"})
	w.purID = w.do(t, call{token: w.pur, method: "GET", path: "/api/v1/me"}).expect(200).String("id")
	w.buyerID = w.do(t, call{token: w.outsider, method: "GET", path: "/api/v1/me"}).expect(200).String("id")
	w.vendorID = w.do(t, call{token: w.pur, method: "POST", path: "/api/v1/vendors",
		body: map[string]any{"name": "WCP", "aliases": []string{}, "defaultCurrency": "USD"}}).expect(201).String("id")
	w.betaID = w.do(t, call{token: w.root, method: "POST", path: "/api/v1/teams",
		body: map[string]any{"slug": "beta", "name": "Beta", "firstAdminUserId": w.admID}}).expect(201).String("id")
	return w
}

// order creates a draft with one unpriced line of quantity 2 per team.
func (w *buyerWorld) order(t *testing.T, teams ...string) *result {
	t.Helper()
	o := w.do(t, call{token: w.pur, method: "POST", path: "/api/v1/vendor-orders", body: map[string]any{"vendorId": w.vendorID}}).expect(201)
	for _, team := range teams {
		o = w.do(t, call{token: w.pur, method: "POST", path: w.path("/vendor-orders/{}", o.String("id")) + "/lines", ifMatch: o.ETag(),
			body: map[string]any{"teamId": team, "name": "part", "quantity": 2}}).expect(201)
	}
	return o
}

// body is the full PUT body matching the order as created, with changes applied.
func (w *buyerWorld) body(changes map[string]any) map[string]any {
	b := map[string]any{"vendorId": w.vendorID, "currency": "USD", "ownerIds": []string{w.purID}}
	for k, v := range changes {
		b[k] = v
	}
	return b
}

// assign sets the order's buyers as the purchaser.
func (w *buyerWorld) assign(t *testing.T, o *result, ids ...string) *result {
	t.Helper()
	return w.do(t, call{token: w.pur, method: "PUT", path: w.path("/vendor-orders/{}", o.String("id")), ifMatch: o.ETag(),
		body: w.body(map[string]any{"buyerIds": append([]string{}, ids...)})}).expect(200)
}

func lineOf(o *result, i int) map[string]any { return o.JSON()["lines"].([]any)[i].(map[string]any) }

// lineBody is the full line PUT body matching l, with changes applied.
func lineBody(l map[string]any, changes map[string]any) map[string]any {
	b := map[string]any{"teamId": l["teamId"], "name": l["name"], "sku": l["sku"], "quantity": l["quantity"], "unitPrice": l["unitPrice"]}
	for k, v := range changes {
		b[k] = v
	}
	return b
}

// A buyer without roles reads all of the assigned order and nothing else; being a buyer never hides what a
// team member saw before.
func TestHTTPBuyerVisibility(t *testing.T) {
	w := setupBuyers(t)
	mine := w.assign(t, w.order(t, w.teamID, w.betaID), w.buyerID)
	other := w.order(t, w.teamID)
	betaOnly := w.assign(t, w.order(t, w.betaID), w.memID)

	got := w.do(t, call{token: w.outsider, method: "GET", path: w.path("/vendor-orders/{}", mine.String("id"))}).expect(200).JSON()
	buyers := got["buyers"].([]any)
	if len(got["lines"].([]any)) != 2 || got["restricted"] != false || len(buyers) != 1 || buyers[0].(map[string]any)["id"] != w.buyerID {
		t.Fatalf("buyer view: %v", got)
	}
	w.do(t, call{token: w.outsider, method: "GET", path: w.path("/vendor-orders/{}", other.String("id"))}).expect(404, "not_found")
	for _, q := range []string{"", "?buyerId=me"} {
		rows := w.do(t, call{token: w.outsider, method: "GET", path: "/api/v1/vendor-orders" + q}).expect(200).Items()
		if len(rows) != 1 {
			t.Fatalf("buyer list %q = %v", q, rows)
		}
		if row := rows[0].(map[string]any); row["id"] != mine.String("id") || row["restricted"] != false || row["lineCount"] != float64(2) {
			t.Errorf("buyer row = %v", row)
		}
	}

	restricted := map[string]any{}
	for _, r := range w.do(t, call{token: w.mem, method: "GET", path: "/api/v1/vendor-orders"}).expect(200).Items() {
		row := r.(map[string]any)
		restricted[row["id"].(string)] = row["restricted"]
	}
	if len(restricted) != 3 || restricted[mine.String("id")] != true || restricted[other.String("id")] != true || restricted[betaOnly.String("id")] != false {
		t.Errorf("member who is a buyer lists %v", restricted)
	}
}

// A buyer fills in prices and with_checkout entries, places the order, and is refused everything else.
func TestHTTPBuyerWrites(t *testing.T) {
	w := setupBuyers(t)
	o := w.assign(t, w.order(t, w.teamID), w.buyerID)
	op := w.path("/vendor-orders/{}", o.String("id"))
	cp := op + "/cost-entries"
	o = w.do(t, call{token: w.pur, method: "POST", path: cp, ifMatch: o.ETag(), body: costBody("fee", "separate", "USD", "1", "", nil)}).expect(201)
	separate := w.path("/cost-entries/{}", entryIDs(o.JSON())[0])
	lineID := lineOf(o, 0)["id"].(string)
	lp := w.path("/vendor-order-lines/{}", lineID)
	forbidden := func(method, path string, body any) {
		t.Helper()
		w.do(t, call{token: w.outsider, method: method, path: path, ifMatch: o.ETag(), body: body}).expect(403, "forbidden")
	}

	forbidden("PUT", lp, lineBody(lineOf(o, 0), map[string]any{"quantity": 3}))
	forbidden("PUT", lp, lineBody(lineOf(o, 0), map[string]any{"name": "other"}))
	forbidden("PUT", lp, lineBody(lineOf(o, 0), map[string]any{"unitsPerPack": 2}))
	forbidden("POST", op+"/lines", map[string]any{"teamId": w.teamID, "name": "extra", "quantity": 1})
	forbidden("PUT", op, w.body(map[string]any{"currency": "TWD"}))
	forbidden("PUT", op, w.body(map[string]any{"buyerIds": []string{w.buyerID, w.memID}}))
	forbidden("PUT", op, w.body(map[string]any{"chargedAmountBase": "5"}))
	forbidden("PUT", separate, costBody("fee", "separate", "USD", "2", "", nil))
	forbidden("DELETE", separate, nil)
	forbidden("POST", op+"/cancel", map[string]any{"reason": "x"})

	o = w.do(t, call{token: w.outsider, method: "PUT", path: lp, ifMatch: o.ETag(), body: lineBody(lineOf(o, 0), map[string]any{"unitPrice": "5"})}).expect(200)
	// On a pack line the client must send the pack size back; leaving it out means 1.
	o = w.do(t, call{token: w.pur, method: "PUT", path: lp, ifMatch: o.ETag(), body: lineBody(lineOf(o, 0), map[string]any{"unitsPerPack": 30})}).expect(200)
	forbidden("PUT", lp, lineBody(lineOf(o, 0), map[string]any{"unitPrice": "6"}))
	o = w.do(t, call{token: w.outsider, method: "PUT", path: lp, ifMatch: o.ETag(), body: lineBody(lineOf(o, 0), map[string]any{"unitPrice": "6", "unitsPerPack": 30})}).expect(200)
	o = w.do(t, call{token: w.outsider, method: "PUT", path: op, ifMatch: o.ETag(),
		body: w.body(map[string]any{"buyerIds": []string{w.buyerID}, "externalOrderNo": "A-1", "paymentNote": "card"})}).expect(200)
	o = w.do(t, call{token: w.outsider, method: "POST", path: cp, ifMatch: o.ETag(), body: costBody("shipping", "with_checkout", "USD", "3", "", nil)}).expect(201)
	entry := w.path("/cost-entries/{}", entryIDs(o.JSON())[1])
	o = w.do(t, call{token: w.outsider, method: "PUT", path: entry, ifMatch: o.ETag(), body: costBody("shipping", "with_checkout", "USD", "4", "", nil)}).expect(200)
	o = w.do(t, call{token: w.outsider, method: "DELETE", path: entry, ifMatch: o.ETag()}).expect(200)
	forbidden("PUT", separate, costBody("fee", "with_checkout", "USD", "1", "", nil))
	o = w.do(t, call{token: w.outsider, method: "POST", path: cp, ifMatch: o.ETag(), body: costBody("tax", "with_checkout", "USD", "1", "", nil)}).expect(201)
	tax := w.path("/cost-entries/{}", entryIDs(o.JSON())[1])
	forbidden("PUT", tax, costBody("tax", "separate", "USD", "1", "", nil))

	o = w.do(t, call{token: w.outsider, method: "POST", path: op + "/place", ifMatch: o.ETag()}).expect(200)
	forbidden("POST", cp, costBody("refund", "separate", "USD", "-1", "back", map[string]any{"refundMethod": "cash"}))
	forbidden("POST", op+"/unplace", map[string]any{"reason": "x"})
	forbidden("POST", lp+"/close", map[string]any{"type": "not_obtained", "reason": "x"})

	// Two buyers' clients read the same version: the second write is stale.
	stale := o.ETag()
	charged := w.body(map[string]any{"externalOrderNo": "A-1", "paymentNote": "card", "chargedAmountBase": "12"})
	o = w.do(t, call{token: w.outsider, method: "PUT", path: op, ifMatch: stale, body: charged}).expect(200)
	w.do(t, call{token: w.outsider, method: "PUT", path: op, ifMatch: stale, body: charged}).expect(412, "version_conflict")
	o = w.do(t, call{token: w.outsider, method: "POST", path: tax + "/void", ifMatch: o.ETag(), body: map[string]any{"reason": "included"}}).expect(200)
	if o.String("chargedAmountBase") != "12" || o.String("status") != "placed" {
		t.Errorf("order = %s", o.Body)
	}
}

// Assigning and removing buyers, their notification and their task count.
func TestHTTPBuyerAssignment(t *testing.T) {
	w := setupBuyers(t)
	o := w.order(t, w.teamID)
	op := w.path("/vendor-orders/{}", o.String("id"))
	events := func(user string) int64 {
		t.Helper()
		n, err := w.st.DB.Collection("eventOutbox").CountDocuments(context.Background(), bson.D{
			{Key: "type", Value: "assignment.added"}, {Key: "recipient", Value: user}, {Key: "objectId", Value: o.String("id")}})
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	toBuy := func() any {
		t.Helper()
		m := w.do(t, call{token: w.outsider, method: "GET", path: "/api/v1/me/tasks"}).expect(200).JSON()
		return m["vendorOrdersToBuy"].(map[string]any)["count"]
	}

	bad := w.do(t, call{token: w.pur, method: "PUT", path: op, ifMatch: o.ETag(),
		body: w.body(map[string]any{"buyerIds": []string{"000000000000000000000001"}})}).expect(400, "invalid_request")
	if c := bad.fieldCodes()["buyerIds"]; c != "not_found" {
		t.Errorf("unknown buyer code = %q", c)
	}
	o = w.assign(t, o, w.buyerID, w.buyerID)
	// Omitted buyerIds keeps the buyers.
	o = w.do(t, call{token: w.pur, method: "PUT", path: op, ifMatch: o.ETag(), body: w.body(nil)}).expect(200)
	if n := len(o.JSON()["buyers"].([]any)); n != 1 {
		t.Fatalf("buyers = %d", n)
	}
	o = w.assign(t, o, w.buyerID, w.memID)
	if a, b := events(w.buyerID), events(w.memID); a != 1 || b != 1 {
		t.Errorf("assignment.added = %d, %d", a, b)
	}
	if n := toBuy(); n != float64(1) {
		t.Errorf("vendorOrdersToBuy = %v", n)
	}

	o = w.assign(t, o)
	w.do(t, call{token: w.outsider, method: "GET", path: op}).expect(404, "not_found")
	w.do(t, call{token: w.outsider, method: "PUT", path: op, ifMatch: o.ETag(), body: w.body(nil)}).expect(403, "forbidden")

	// Only drafts count as to buy.
	o = w.assign(t, o, w.buyerID)
	o = w.do(t, call{token: w.pur, method: "POST", path: op + "/cancel", ifMatch: o.ETag(), body: map[string]any{"reason": "x"}}).expect(200)
	if n := toBuy(); n != float64(0) {
		t.Errorf("vendorOrdersToBuy after cancel = %v", n)
	}
	w.do(t, call{token: w.pur, method: "PUT", path: op, ifMatch: o.ETag(), body: w.body(map[string]any{"buyerIds": []string{}})}).expect(409, "invalid_transition")
}
