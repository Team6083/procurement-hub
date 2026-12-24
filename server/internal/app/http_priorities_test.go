package app

import "testing"

// A team turns priorities off, in any combination: new items cannot use them, items that have one keep it (#158).
func TestHTTPTeamPriorities(t *testing.T) {
	w := setup(t)
	tp := w.path("/teams/{}", w.teamID)
	team := w.do(t, call{token: w.adm, method: "GET", path: tp}).expect(200)
	if n := len(team.JSON()["enabledPriorities"].([]any)); n != 5 {
		t.Fatalf("a team starts with %d priorities, want 5", n)
	}
	id, _ := w.openBatch(t, "Round 1")
	items := w.path("/batches/{}", id) + "/items"
	body := func(priority int) map[string]any {
		b := itemBody("a")
		b["priority"] = priority
		return b
	}
	it := w.do(t, call{token: w.mem, method: "POST", path: items, body: body(3)}).expect(201)

	patch := func(v []int) call {
		return call{token: w.adm, method: "PATCH", path: tp, ifMatch: team.ETag(), body: map[string]any{"enabledPriorities": v}, skipRequestValidation: true}
	}
	for _, bad := range [][]int{{}, {0, 1}, {6}, {2, 2}} {
		if f := w.do(t, patch(bad)).expect(400, "invalid_request").fieldCodes(); f["enabledPriorities"] == "" {
			t.Errorf("%v: field errors = %v", bad, f)
		}
	}
	team = w.do(t, patch([]int{5, 1})).expect(200)
	if got := team.JSON()["enabledPriorities"].([]any); len(got) != 2 || got[0] != 1.0 || got[1] != 5.0 {
		t.Errorf("enabledPriorities = %v", got)
	}

	if f := w.do(t, call{token: w.mem, method: "POST", path: items, body: body(3)}).expect(400, "invalid_request").fieldCodes(); f["priority"] != "invalid" {
		t.Errorf("field errors = %v", f)
	}
	w.do(t, call{token: w.mem, method: "POST", path: items, body: body(5)}).expect(201)

	// The existing item keeps P3 when something else changes, and cannot move to another level that is off.
	ip := w.path("/items/{}", it.String("id"))
	keep := body(3)
	keep["quantity"] = 9
	it = w.do(t, call{token: w.mem, method: "PUT", path: ip, ifMatch: it.ETag(), body: keep}).expect(200)
	w.do(t, call{token: w.mem, method: "PUT", path: ip, ifMatch: it.ETag(), body: body(4)}).expect(400, "invalid_request")
	it = w.do(t, call{token: w.mem, method: "POST", path: ip + "/withdraw", ifMatch: it.ETag()}).expect(200)
	cp := w.do(t, call{token: w.mem, method: "POST", path: ip + "/copy", ifMatch: it.ETag()}).expect(201)
	if cp.JSON()["priority"] != 3.0 {
		t.Errorf("copied priority = %v", cp.JSON()["priority"])
	}
}
