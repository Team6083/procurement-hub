package app

import "testing"

// A delivery remembers the vendor orders it belongs to: they list their open lines, rank first among the
// suggestions, can be changed later and do not limit matching (#159).
func TestHTTPDeliveryVendorOrders(t *testing.T) {
	w := setup(t)
	f := w.placedOrder(t)
	// A newer order with a line of the same name.
	newer := w.do(t, call{token: f.buyer, method: "POST", path: "/api/v1/vendor-orders", body: map[string]any{"vendorId": f.vendorID}}).expect(201)
	np := w.path("/vendor-orders/{}", newer.String("id"))
	newer = w.do(t, call{token: f.buyer, method: "POST", path: np + "/lines", ifMatch: newer.ETag(), body: map[string]any{"teamId": w.teamID, "name": "motor", "quantity": 3, "unitPrice": "1"}}).expect(201)
	deliver := func(orders ...string) call {
		return call{token: f.recv, method: "POST", path: "/api/v1/deliveries", body: map[string]any{"vendorOrderIds": orders, "lines": []map[string]any{{"name": "motor", "goodQuantity": 1}}}}
	}
	id := newer.String("id")
	w.do(t, deliver(id)).expect(422, "order_not_placed")
	w.do(t, deliver("000000000000000000000001")).expect(400, "invalid_request")
	w.do(t, call{token: f.buyer, method: "POST", path: np + "/place", ifMatch: newer.ETag()}).expect(200)

	// Candidates: the older order first, unless the newer one is chosen; the chosen orders alone list their open lines.
	first := func(path string) (string, any, int) {
		t.Helper()
		cs := w.do(t, call{token: f.recv, method: "GET", path: path}).expect(200).Items()
		if len(cs) == 0 {
			t.Fatalf("%s: no candidates", path)
		}
		c := cs[0].(map[string]any)
		return c["vendorOrderId"].(string), c["matchedBy"], len(cs)
	}
	const cand = "/api/v1/purchasing/match-candidates?"
	if o, _, n := first(cand + "name=motor"); o != f.orderID || n != 2 {
		t.Errorf("nothing chosen: %s first of %d", o, n)
	}
	if o, by, n := first(cand + "name=motor&vendorOrderIds=" + id); o != id || by != "name" || n != 2 {
		t.Errorf("newer chosen: %s first of %d by %v", o, n, by)
	}
	if o, by, n := first(cand + "vendorOrderIds=" + id); o != id || by != "order" || n != 1 {
		t.Errorf("order alone: %s first of %d by %v", o, n, by)
	}
	w.do(t, call{token: f.recv, method: "GET", path: cand + "vendorOrderIds=x"}).expect(400, "invalid_request")

	d := w.do(t, deliver(id, id)).expect(201)
	chosen := func(d *result) []any { return d.JSON()["vendorOrders"].([]any) }
	if vs := chosen(d); len(vs) != 1 || vs[0].(map[string]any)["id"] != id || vs[0].(map[string]any)["vendorName"] != "WCP" {
		t.Fatalf("vendorOrders = %v", vs)
	}
	lineID := d.JSON()["lines"].([]any)[0].(map[string]any)["id"].(string)
	if o, _, _ := first(w.path("/delivery-lines/{}/suggestions", lineID)); o != id {
		t.Errorf("suggestion = %s, want the chosen order", o)
	}
	for order, want := range map[string]int{id: 1, f.orderID: 0} {
		if n := len(w.do(t, call{token: f.recv, method: "GET", path: "/api/v1/deliveries?vendorOrderId=" + order}).expect(200).Items()); n != want {
			t.Errorf("deliveries of %s = %d, want %d", order, n, want)
		}
	}

	// The choice does not limit matches.
	d = w.do(t, call{token: f.recv, method: "PUT", path: w.path("/delivery-lines/{}/matches", lineID), ifMatch: d.ETag(),
		body: map[string]any{"matches": []map[string]any{{"vendorOrderLineId": f.lineID, "goodQuantity": 1, "problemQuantity": 0}}}}).expect(200)

	put := func(token, etag string, orders ...string) *result {
		return w.do(t, call{token: token, method: "PUT", path: w.path("/deliveries/{}/vendor-orders", d.String("id")), ifMatch: etag, body: map[string]any{"vendorOrderIds": append([]string{}, orders...)}})
	}
	put(w.mem, d.ETag(), id).expect(404, "not_found")
	put(w.root, d.ETag(), id).expect(403, "forbidden")
	// An order chosen before may stay after it went back to draft.
	cur := w.do(t, call{token: f.buyer, method: "GET", path: np}).expect(200)
	w.do(t, call{token: f.buyer, method: "POST", path: np + "/unplace", ifMatch: cur.ETag(), body: map[string]any{"reason": "oops"}}).expect(200)
	old := d.ETag()
	d = put(f.recv, old, id, f.orderID).expect(200)
	if n := len(chosen(d)); n != 2 {
		t.Errorf("chosen = %d", n)
	}
	put(f.recv, old, id).expect(412, "version_conflict")
	d = put(f.recv, d.ETag()).expect(200)
	if n := len(chosen(d)); n != 0 {
		t.Errorf("cleared = %d", n)
	}
	put(f.recv, d.ETag(), id).expect(422, "order_not_placed")
	d = w.do(t, call{token: f.recv, method: "POST", path: w.path("/deliveries/{}/void", d.String("id")), ifMatch: d.ETag(), body: map[string]any{"reason": "wrong box"}}).expect(200)
	put(f.recv, d.ETag(), f.orderID).expect(409, "invalid_transition")
}
