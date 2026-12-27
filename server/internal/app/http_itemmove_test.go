package app

import "testing"

// Undecided items move to another or a new batch of the team, all or nothing (#151).
func TestHTTPMoveItems(t *testing.T) {
	w := setup(t)
	from, _ := w.openBatch(t, "Round 1")
	to, _ := w.openBatch(t, "Round 2")
	fp := w.path("/batches/{}", from)
	add := func(token, batch, name string) map[string]any {
		return w.do(t, call{token: token, method: "POST", path: w.path("/batches/{}/items", batch), body: itemBody(name)}).expect(201).JSON()
	}
	ref := func(items ...map[string]any) []map[string]any {
		out := []map[string]any{}
		for _, it := range items {
			out = append(out, map[string]any{"itemId": it["id"], "version": it["version"]})
		}
		return out
	}
	move := func(token, batch string, target any, items ...map[string]any) *result {
		body := map[string]any{"items": ref(items...)}
		if id, ok := target.(string); ok {
			body["targetBatchId"] = id
		} else {
			body["newBatch"] = target
		}
		return w.do(t, call{token: token, method: "POST", path: w.path("/batches/{}/items/move", batch), body: body})
	}
	count := func(batch string) int {
		return len(w.do(t, call{token: w.adm, method: "GET", path: w.path("/batches/{}/items", batch)}).expect(200).Items())
	}
	add(w.mem, to, "existing")
	a, b, c := add(w.mem, from, "a"), add(w.mem, from, "b"), add(w.adm, from, "c")

	// Refused moves change nothing.
	move(w.mem, from, to, a, c).expect(403, "forbidden")
	move(w.mem, from, from, a).expect(400, "invalid_request")
	stale := map[string]any{"id": b["id"], "version": float64(99)}
	if items := move(w.mem, from, to, a, stale).expect(412, "version_conflict").JSON()["error"].(map[string]any)["details"].(map[string]any)["items"].([]any); items[0].(map[string]any)["stale"] != false || items[1].(map[string]any)["stale"] != true {
		t.Errorf("stale = %v", items)
	}
	beta := w.do(t, call{token: w.root, method: "POST", path: "/api/v1/teams", body: map[string]any{"slug": "beta", "name": "Beta", "firstAdminUserId": w.admID}}).expect(201).String("id")
	other := w.do(t, call{token: w.adm, method: "POST", path: w.path("/teams/{}/batches", beta), body: map[string]any{"title": "Other team"}}).expect(201).String("id")
	move(w.adm, from, other, a).expect(400, "invalid_request")
	if n := count(from); n != 3 {
		t.Fatalf("%d items left after refused moves", n)
	}

	// The requester moves an item to a batch that already has one: it gets the next number.
	got := move(w.mem, from, to, a).expect(200).JSON()
	if it := got["items"].([]any)[0].(map[string]any); it["id"] != a["id"] || it["batchId"] != to || it["seqNo"] != float64(2) || got["batch"].(map[string]any)["id"] != to {
		t.Fatalf("moved = %v", got)
	}
	for batch, action := range map[string]string{from: "item.moved_out", to: "item.moved_in"} {
		found := false
		for _, ev := range w.do(t, call{token: w.mem, method: "GET", path: "/api/v1/audit?objectType=batch&objectId=" + batch}).expect(200).Items() {
			found = found || ev.(map[string]any)["action"] == action
		}
		if !found {
			t.Errorf("no %s event in the batch's timeline", action)
		}
	}

	// A member's new batch is a private proposal draft; a bad title creates nothing.
	move(w.mem, from, map[string]any{"title": " "}, b).expect(400, "invalid_request")
	got = move(w.mem, from, map[string]any{"title": "Later"}, b).expect(200).JSON()
	draft := got["batch"].(map[string]any)
	if it := got["items"].([]any)[0].(map[string]any); draft["status"] != "proposal_draft" || it["batchId"] != draft["id"] || it["seqNo"] != float64(1) {
		t.Fatalf("new batch = %v", got)
	}

	// During the review an admin postpones items: the returned one starts over as pending. Decided items stay.
	d, e := add(w.mem, from, "d"), add(w.mem, from, "e")
	cur := w.do(t, call{token: w.adm, method: "GET", path: fp}).expect(200)
	w.do(t, call{token: w.adm, method: "POST", path: fp + "/transitions", ifMatch: cur.ETag(), body: map[string]any{"action": "close"}}).expect(200)
	w.do(t, call{token: w.appr, method: "POST", path: fp + "/reviews", body: map[string]any{"decisions": []map[string]any{
		{"itemId": d["id"], "decision": "return", "comment": "which size?", "version": d["version"]},
		{"itemId": e["id"], "decision": "approve", "version": e["version"]}}}}).expect(200)
	d, e = w.item(t, from, d["id"].(string)), w.item(t, from, e["id"].(string))
	move(w.adm, from, map[string]any{"title": "Next"}, d, e).expect(422, "item_not_movable")
	move(w.adm, from, map[string]any{"title": "Mine", "propose": true}, d).expect(422, "item_not_movable") // a proposal draft would hide it from its requester
	move(w.mem, to, from, w.item(t, to, a["id"].(string))).expect(422, "batch_not_collecting")
	// f relates to d and stays, returned as well.
	fb := itemBody("f")
	fb["relatedItemId"] = d["id"]
	f := w.do(t, call{token: w.mem, method: "POST", path: fp + "/items", body: fb}).expect(201).JSON()
	w.do(t, call{token: w.appr, method: "POST", path: fp + "/reviews", body: map[string]any{"decisions": []map[string]any{
		{"itemId": f["id"], "decision": "return", "comment": "why?", "version": f["version"]}}}}).expect(200)
	f = w.item(t, from, f["id"].(string))
	// g relates to d too, but moves with it.
	gb := itemBody("g")
	gb["relatedItemId"] = d["id"]
	g := w.do(t, call{token: w.mem, method: "POST", path: fp + "/items", body: gb}).expect(201).JSON()
	got = move(w.adm, from, map[string]any{"title": "Next"}, c, d, g).expect(200).JSON()
	if got["batch"].(map[string]any)["status"] != "draft" || len(got["items"].([]any)) != 3 {
		t.Fatalf("postponed = %v", got)
	}
	if it := got["items"].([]any)[1].(map[string]any); it["id"] != d["id"] || it["status"] != "pending" || it["review"] != nil || it["requesterId"] != w.memID {
		t.Errorf("returned item after the move = %v", it)
	}
	if it := got["items"].([]any)[2].(map[string]any); it["id"] != g["id"] || it["relatedItemId"] != d["id"] {
		t.Errorf("item moved with the one it relates to = %v", it)
	}
	if n := count(from); n != 2 {
		t.Errorf("%d items left, want the approved one and f", n)
	}
	// f no longer points outside its batch, which is no edit by its requester: resubmitting still needs a note (#177).
	left := w.item(t, from, f["id"].(string))
	if left["relatedItemId"] != nil || left["version"] != f["version"].(float64)+1 {
		t.Errorf("related item left behind = %v", left)
	}
	w.do(t, call{token: w.mem, method: "POST", path: w.path("/items/{}/resubmit", f["id"].(string)), ifMatch: `"` + itoa(w.itemVersion(t, from, f["id"].(string))) + `"`}).expect(422, "item_not_edited")
	cleared := false
	for _, ev := range w.do(t, call{token: w.mem, method: "GET", path: "/api/v1/audit?objectType=batch&objectId=" + from}).expect(200).Items() {
		cleared = cleared || ev.(map[string]any)["action"] == "item.relation_cleared"
	}
	if !cleared {
		t.Error("no item.relation_cleared event in the batch's timeline")
	}
	// An item of another batch cannot be related to.
	w.do(t, call{token: w.mem, method: "POST", path: fp + "/items", body: fb}).expect(400, "invalid_request")
}
