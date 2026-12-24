package app

import "testing"

// The optional needed-by date: part of the item until it is approved, then changed by team admins only,
// as long as the item is still being purchased (#40).
func TestHTTPNeededBy(t *testing.T) {
	w := setup(t)
	buyer := w.userWithRoles(t, "buyer", false, []string{"purchaser"})
	id, _ := w.openBatch(t, "Round 1")
	items := w.path("/batches/{}", id) + "/items"
	a := w.do(t, call{token: w.mem, method: "POST", path: items, body: itemBody("a")}).expect(201)
	if a.JSON()["neededBy"] != nil {
		t.Errorf("default neededBy = %v", a.JSON()["neededBy"])
	}
	ap := w.path("/items/{}", a.String("id"))
	put := func(date any) call {
		return call{token: w.mem, method: "PUT", path: ap, ifMatch: a.ETag(), body: withVendor("a", map[string]any{"neededBy": date}), skipRequestValidation: true}
	}
	if f := w.do(t, put("01/02/2020")).expect(400, "invalid_request").fieldCodes(); f["neededBy"] != "invalid" {
		t.Errorf("field errors = %v", f)
	}
	a = w.do(t, put("2020-01-02")).expect(200) // a past date is fine
	if a.String("neededBy") != "2020-01-02" {
		t.Errorf("neededBy = %v", a.JSON()["neededBy"])
	}
	a = w.do(t, put(nil)).expect(200)
	if a.JSON()["neededBy"] != nil {
		t.Errorf("cleared neededBy = %v", a.JSON()["neededBy"])
	}
	set := func(token, path, etag string, body map[string]any) call {
		return call{token: token, method: "PUT", path: path + "/needed-by", ifMatch: etag, body: body, skipRequestValidation: true}
	}
	date := map[string]any{"neededBy": "2030-05-06"}
	w.do(t, set(w.adm, ap, a.ETag(), date)).expect(409, "invalid_transition") // pending

	ids := w.confirmedBatchWith(t, "Round 2", withVendor("b", map[string]any{"neededBy": "2030-01-01"}))
	bp := w.path("/items/{}", ids[0])
	find := func() map[string]any {
		t.Helper()
		for _, g := range w.do(t, call{token: buyer, method: "GET", path: "/api/v1/purchasing/queue"}).expect(200).Items() {
			for _, it := range g.(map[string]any)["items"].([]any) {
				if m := it.(map[string]any); m["id"] == ids[0] {
					return m
				}
			}
		}
		t.Fatal("item not in the queue")
		return nil
	}
	cur := find()
	if cur["neededBy"] != "2030-01-01" {
		t.Errorf("queue neededBy = %v", cur["neededBy"])
	}
	etag := `"` + itoa(int(cur["version"].(float64))) + `"`
	w.do(t, set(w.mem, bp, etag, date)).expect(403, "forbidden")
	w.do(t, set(w.adm, bp, etag, map[string]any{})).expect(400, "invalid_request")
	w.do(t, set(w.adm, bp, etag, map[string]any{"neededBy": "soon"})).expect(400, "invalid_request")
	b := w.do(t, set(w.adm, bp, etag, date)).expect(200)
	if b.String("neededBy") != "2030-05-06" || b.String("status") != "approved" {
		t.Errorf("changed item: %s", b.Body)
	}
	w.do(t, set(w.adm, bp, etag, date)).expect(412, "version_conflict")
	audited := false
	for _, e := range w.do(t, call{token: w.mem, method: "GET", path: "/api/v1/audit?objectType=item&objectId=" + ids[0]}).expect(200).Items() {
		audited = audited || e.(map[string]any)["action"] == "item.needed_by_changed"
	}
	if !audited {
		t.Error("the change is not in the audit log")
	}

	vendor := w.do(t, call{token: buyer, method: "POST", path: "/api/v1/vendors", body: map[string]any{"name": "WCP", "aliases": []string{}, "defaultCurrency": "USD"}}).expect(201)
	o := w.do(t, call{token: buyer, method: "POST", path: "/api/v1/vendor-orders", body: map[string]any{"vendorId": vendor.String("id"), "itemIds": ids}}).expect(201)
	if l := o.JSON()["lines"].([]any)[0].(map[string]any); l["neededBy"] != "2030-05-06" {
		t.Errorf("line neededBy = %v", l["neededBy"])
	}

	// Finished: handled outside the system.
	done := w.confirmedBatchWith(t, "Round 3", itemBody("c"))
	dp := w.path("/items/{}", done[0])
	v := 0
	for _, g := range w.do(t, call{token: buyer, method: "GET", path: "/api/v1/purchasing/queue"}).expect(200).Items() {
		for _, it := range g.(map[string]any)["items"].([]any) {
			if m := it.(map[string]any); m["id"] == done[0] {
				v = int(m["version"].(float64))
			}
		}
	}
	x := w.do(t, call{token: buyer, method: "POST", path: dp + "/external", ifMatch: `"` + itoa(v) + `"`, body: map[string]any{"reason": "bought in a shop"}}).expect(200)
	w.do(t, set(w.adm, dp, x.ETag(), date)).expect(409, "invalid_transition")
}
