package app

import "testing"

// Everyone who can read an approved item sees who approved it: the team, the purchasing queue and the reduced
// view of a batch a purchaser cannot otherwise read (#69). The latter two also name the requester, whom a purchaser
// outside the team cannot look up (#189).
func TestHTTPItemApprover(t *testing.T) {
	w := setup(t)
	buyer := w.userWithRoles(t, "buyer", false, []string{"purchaser"})
	id, items := w.confirmedBatch(t, "Round 1", "motor")
	want := func(where string, it any) {
		t.Helper()
		a, _ := it.(map[string]any)["approver"].(map[string]any)
		if a["id"] != w.apprID || a["displayName"] != "Appr" {
			t.Errorf("%s: approver = %v", where, a)
		}
	}
	wantRequester := func(where string, it any) {
		t.Helper()
		r, _ := it.(map[string]any)["requester"].(map[string]any)
		p, _ := r["profile"].(map[string]any)
		if r["id"] != w.memID || r["displayName"] != "Mem" || p["name"] != "Mem" {
			t.Errorf("%s: requester = %v", where, r)
		}
	}
	want("team", w.item(t, id, items[0]))
	q := w.do(t, call{token: buyer, method: "GET", path: "/api/v1/purchasing/queue"}).expect(200).Items()
	queued := q[0].(map[string]any)["items"].([]any)[0]
	want("queue", queued)
	wantRequester("queue", queued)

	team := w.do(t, call{token: w.adm, method: "GET", path: w.path("/teams/{}", w.teamID)}).expect(200)
	w.do(t, call{token: w.adm, method: "PATCH", path: w.path("/teams/{}", w.teamID), ifMatch: team.ETag(), body: map[string]any{"visibility": "members"}}).expect(200)
	reduced := w.do(t, call{token: buyer, method: "GET", path: w.path("/batches/{}", id) + "/items"}).expect(200).Items()[0]
	want("reduced", reduced)
	wantRequester("reduced", reduced)
	if _, has := reduced.(map[string]any)["review"]; has {
		t.Error("the reduced view must not contain the review")
	}

	// Not approved: no approver.
	open, _ := w.openBatch(t, "Round 2")
	p := w.do(t, call{token: w.mem, method: "POST", path: w.path("/batches/{}", open) + "/items", body: itemBody("wheel")}).expect(201)
	if a := w.item(t, open, p.String("id"))["approver"]; a != nil {
		t.Errorf("pending item: approver = %v", a)
	}
}
