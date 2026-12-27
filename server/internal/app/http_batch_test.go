package app

import (
	"fmt"
	"testing"
	"time"

	"github.com/team6083/procurement-hub/server/internal/service"
)

func deadline(h int) string {
	return time.Now().UTC().Add(time.Duration(h) * time.Hour).Format(time.RFC3339)
}

// openBatch creates a draft, sets assignments and opens it for collection.
func (w *world) openBatch(t *testing.T, title string) (id string, version *result) {
	t.Helper()
	b := w.do(t, call{token: w.adm, method: "POST", path: w.path("/teams/{}/batches", w.teamID), body: map[string]any{"title": title}}).expect(201)
	id = b.String("id")
	if b.String("status") != "draft" {
		t.Fatalf("status = %s", b.String("status"))
	}
	p := w.path("/batches/{}", id)
	b = w.do(t, call{token: w.adm, method: "PATCH", path: p, ifMatch: b.ETag(), body: map[string]any{"deadline": deadline(48)}}).expect(200)
	b = w.do(t, call{token: w.adm, method: "PUT", path: p + "/assignments", ifMatch: b.ETag(), body: map[string]any{
		"approvers": []string{w.apprID}, "purchasers": []string{}}}).expect(200)
	b = w.do(t, call{token: w.adm, method: "POST", path: p + "/transitions", ifMatch: b.ETag(), body: map[string]any{"action": "open"}}).expect(200)
	if b.String("status") != "collecting" {
		t.Fatalf("status = %s", b.String("status"))
	}
	return id, b
}

// The whole review flow over HTTP.
func TestHTTPBatchLifecycle(t *testing.T) {
	w := setup(t)
	id, _ := w.openBatch(t, "Round 1")
	bp := w.path("/batches/{}", id)

	// Adding items: members only; outsiders can read a public batch but not write.
	w.do(t, call{token: w.outsider, method: "GET", path: bp}).expect(200)
	w.do(t, call{token: w.outsider, method: "POST", path: bp + "/items", body: itemBody("x")}).expect(403, "forbidden")
	w.do(t, call{token: w.root, method: "POST", path: bp + "/items", body: itemBody("x")}).expect(403, "forbidden") // not a member
	var itemIDs []string
	var first *result
	for _, n := range []string{"a", "b", "c", "d"} {
		it := w.do(t, call{token: w.mem, method: "POST", path: bp + "/items", body: itemBody(n)}).expect(201)
		itemIDs = append(itemIDs, it.String("id"))
		if first == nil {
			first = it
		}
	}
	if n := len(w.do(t, call{token: w.outsider, method: "GET", path: bp + "/items"}).expect(200).Items()); n != 4 {
		t.Fatalf("items = %d", n)
	}

	// Validation errors name the offending fields.
	bad := itemBody("bad")
	bad["quantity"] = 0
	bad["estimatedUnitPrice"] = map[string]any{"amount": "1.234", "currency": "USD"}
	v := w.do(t, call{token: w.mem, method: "POST", path: bp + "/items", body: bad, skipRequestValidation: true}).expect(400, "invalid_request")
	fields := v.fieldCodes()
	if fields["quantity"] != "out_of_range" || fields["estimatedUnitPrice"] != "invalid" {
		t.Errorf("field errors = %v", fields)
	}
	// Purpose is required for members; team admins may leave it empty.
	np := itemBody("nopurpose")
	np["purpose"] = ""
	w.do(t, call{token: w.mem, method: "POST", path: bp + "/items", body: np}).expect(400, "invalid_request")
	jp := itemBody("yen")
	jp["estimatedUnitPrice"] = map[string]any{"amount": "100.5", "currency": "JPY"}
	w.do(t, call{token: w.mem, method: "POST", path: bp + "/items", body: jp}).expect(400, "invalid_request")

	// PUT replaces all editable fields and needs If-Match.
	ip := w.path("/items/{}", itemIDs[0])
	edit := itemBody("a renamed")
	w.do(t, call{token: w.mem, method: "PUT", path: ip, body: edit, skipRequestValidation: true}).expect(428, "if_match_required")
	got := w.do(t, call{token: w.mem, method: "PUT", path: ip, ifMatch: first.ETag(), body: edit}).expect(200)
	if got.String("name") != "a renamed" {
		t.Errorf("name = %s", got.String("name"))
	}
	w.do(t, call{token: w.mem, method: "PUT", path: ip, ifMatch: first.ETag(), body: edit}).expect(412, "version_conflict")
	// System admins may edit any pending item while collecting, though they are not members.
	got = w.do(t, call{token: w.root, method: "PUT", path: ip, ifMatch: got.ETag(), body: itemBody("a by sysadmin")}).expect(200)
	// A member's PUT needs a purpose too; whitespace alone counts as empty.
	for _, purpose := range []string{"", "   "} {
		nb := itemBody("a without purpose")
		nb["purpose"] = purpose
		v := w.do(t, call{token: w.mem, method: "PUT", path: ip, ifMatch: got.ETag(), body: nb}).expect(400, "invalid_request")
		f := v.fieldCodes()
		if f["purpose"] != "required" {
			t.Errorf("purpose %q: field errors = %v", purpose, f)
		}
	}
	w.do(t, call{token: w.appr, method: "PUT", path: ip, ifMatch: got.ETag(), body: edit}).expect(403, "forbidden")
	got = w.do(t, call{token: w.adm, method: "PUT", path: ip, ifMatch: got.ETag(), body: np}).expect(200) // a team admin may leave the purpose empty
	if got.String("purpose") != "" {
		t.Errorf("purpose = %q", got.String("purpose"))
	}
	// Once it is empty, the member's other edits leave it empty (#74); after it is filled in, clearing it is refused again.
	np["quantity"] = 7
	got = w.do(t, call{token: w.mem, method: "PUT", path: ip, ifMatch: got.ETag(), body: np}).expect(200)
	got = w.do(t, call{token: w.mem, method: "PUT", path: ip, ifMatch: got.ETag(), body: edit}).expect(200)
	w.do(t, call{token: w.mem, method: "PUT", path: ip, ifMatch: got.ETag(), body: np}).expect(400, "invalid_request")

	// Close collection -> reviewing; adding is no longer possible (except related items).
	batch := w.do(t, call{token: w.adm, method: "POST", path: bp + "/transitions", ifMatch: w.do(t, call{token: w.adm, method: "GET", path: bp}).ETag(), body: map[string]any{"action": "close"}}).expect(200)
	if batch.String("status") != "reviewing" {
		t.Fatalf("status = %s", batch.String("status"))
	}
	w.do(t, call{token: w.mem, method: "POST", path: bp + "/items", body: itemBody("late")}).expect(403, "forbidden")
	w.do(t, call{token: w.adm, method: "POST", path: bp + "/transitions", ifMatch: batch.ETag(), body: map[string]any{"action": "close"}}).expect(409, "invalid_transition")

	// Review: a plain member may not; returning requires a comment; all-or-nothing.
	decide := func(d ...map[string]any) map[string]any { return map[string]any{"decisions": d} }
	one := func(itemID, dec, comment string) map[string]any {
		m := map[string]any{"itemId": itemID, "decision": dec, "version": w.itemVersion(t, id, itemID)}
		if comment != "" {
			m["comment"] = comment
		}
		return m
	}
	rp := bp + "/reviews"
	w.do(t, call{token: w.mem, method: "POST", path: rp, body: decide(one(itemIDs[0], "approve", ""))}).expect(403, "forbidden")
	w.do(t, call{token: w.appr, method: "POST", path: rp, body: decide(one(itemIDs[0], "approve", ""), one(itemIDs[1], "return", ""))}).expect(400, "invalid_request")
	res := w.do(t, call{token: w.appr, method: "POST", path: rp, body: decide(
		one(itemIDs[0], "approve", ""), one(itemIDs[1], "approve", ""),
		one(itemIDs[2], "return", "which model?"), one(itemIDs[3], "reject", "not needed"))}).expect(200)
	if res.String("batch", "status") != "reviewing" {
		t.Fatalf("batch must wait for the returned item: %s", res.Body)
	}

	// Resubmitting needs an edit first; then the approver confirms the review and the batch moves to purchasing.
	ret := w.do(t, call{token: w.mem, method: "GET", path: bp + "/items"}).expect(200)
	var returned map[string]any
	for _, it := range ret.Items() {
		if m := it.(map[string]any); m["id"] == itemIDs[2] {
			returned = m
		}
	}
	rip := w.path("/items/{}", itemIDs[2])
	ver := `"` + itoa(int(returned["version"].(float64))) + `"`
	w.do(t, call{token: w.mem, method: "POST", path: rip + "/resubmit", ifMatch: ver}).expect(422, "item_not_edited")
	edited := w.do(t, call{token: w.mem, method: "PUT", path: rip, ifMatch: ver, body: itemBody("c clarified")}).expect(200)
	resub := w.do(t, call{token: w.mem, method: "POST", path: rip + "/resubmit", ifMatch: edited.ETag()}).expect(200)
	if resub.String("status") != "pending" {
		t.Fatalf("status = %s", resub.String("status"))
	}
	if n := len(w.do(t, call{token: w.appr, method: "GET", path: "/api/v1/me/tasks"}).expect(200).JSON()["itemsToReview"].([]any)); n != 1 {
		t.Errorf("itemsToReview = %d", n)
	}
	res = w.do(t, call{token: w.appr, method: "POST", path: rp, body: decide(one(itemIDs[2], "approve", ""))}).expect(200)
	if res.String("batch", "status") != "reviewing" {
		t.Fatalf("batch should wait for confirmation: %s", res.Body)
	}
	conf := w.do(t, call{token: w.appr, method: "POST", path: bp + "/transitions", ifMatch: res.ETag(), body: map[string]any{"action": "confirm_review"}}).expect(200)
	if conf.String("status") != "purchasing" {
		t.Fatalf("batch should be purchasing: %s", conf.Body)
	}
	w.do(t, call{token: w.appr, method: "POST", path: rp, body: decide(one(itemIDs[0], "reject", "again"))}).expect(422, "batch_not_reviewing")
}

func TestHTTPForceRejectWithdrawAndTasks(t *testing.T) {
	w := setup(t)
	id, _ := w.openBatch(t, "Round 2")
	bp := w.path("/batches/{}", id)
	a := w.do(t, call{token: w.mem, method: "POST", path: bp + "/items", body: itemBody("a")}).expect(201)
	b := w.do(t, call{token: w.mem, method: "POST", path: bp + "/items", body: itemBody("b")}).expect(201)

	// Withdraw own item while collecting.
	wd := w.do(t, call{token: w.mem, method: "POST", path: w.path("/items/{}", b.String("id")) + "/withdraw", ifMatch: b.ETag()}).expect(200)
	if wd.String("status") != "withdrawn" {
		t.Fatalf("status = %s", wd.String("status"))
	}

	ver := w.do(t, call{token: w.adm, method: "GET", path: bp}).ETag()
	w.do(t, call{token: w.adm, method: "POST", path: bp + "/transitions", ifMatch: ver, body: map[string]any{"action": "close"}}).expect(200)

	fr := w.path("/items/{}", a.String("id")) + "/force-reject"
	w.do(t, call{token: w.appr, method: "POST", path: fr, ifMatch: a.ETag(), body: map[string]any{"reason": "x"}}).expect(403, "forbidden")
	w.do(t, call{token: w.adm, method: "POST", path: fr, ifMatch: a.ETag(), body: map[string]any{"reason": ""}, skipRequestValidation: true}).expect(400, "invalid_request")
	w.do(t, call{token: w.adm, method: "POST", path: fr, ifMatch: a.ETag(), body: map[string]any{"reason": "duplicate"}}).expect(200)
	// The only live item was rejected; confirming the review completes the batch.
	cur := w.do(t, call{token: w.adm, method: "GET", path: bp}).expect(200)
	if st := w.do(t, call{token: w.appr, method: "POST", path: bp + "/transitions", ifMatch: cur.ETag(), body: map[string]any{"action": "confirm_review"}}).expect(200).String("status"); st != "completed" {
		t.Errorf("batch status = %s", st)
	}
}

func TestHTTPProposalsAndTasks(t *testing.T) {
	w := setup(t)
	p := w.do(t, call{token: w.mem, method: "POST", path: w.path("/teams/{}/batches", w.teamID), body: map[string]any{"title": "Please buy", "propose": true}}).expect(201)
	if p.String("status") != "proposal_draft" {
		t.Fatalf("status = %s", p.String("status"))
	}
	bp := w.path("/batches/{}", p.String("id"))
	w.do(t, call{token: w.mem, method: "POST", path: bp + "/items", body: itemBody("first")}).expect(201)
	p = w.do(t, call{token: w.mem, method: "GET", path: bp}).expect(200)
	if n := len(w.do(t, call{token: w.adm, method: "GET", path: "/api/v1/me/tasks"}).expect(200).JSON()["proposalsToHandle"].([]any)); n != 0 {
		t.Errorf("a draft must not be a task for admins: %d", n)
	}
	p = w.do(t, call{token: w.mem, method: "POST", path: bp + "/submit_proposal", ifMatch: p.ETag()}).expect(200)
	if p.String("status") != "proposed" {
		t.Fatalf("status = %s", p.String("status"))
	}
	tasks := w.do(t, call{token: w.adm, method: "GET", path: "/api/v1/me/tasks"}).expect(200)
	if n := len(tasks.JSON()["proposalsToHandle"].([]any)); n != 1 {
		t.Errorf("proposalsToHandle = %d", n)
	}
	w.do(t, call{token: w.appr, method: "POST", path: bp + "/transitions", ifMatch: p.ETag(), body: map[string]any{"action": "withdraw_proposal"}}).expect(403, "forbidden")
	w.do(t, call{token: w.adm, method: "POST", path: bp + "/transitions", ifMatch: p.ETag(), body: map[string]any{"action": "reject_proposal"}}).expect(422, "reason_required")
	rej := w.do(t, call{token: w.adm, method: "POST", path: bp + "/transitions", ifMatch: p.ETag(), body: map[string]any{"action": "reject_proposal", "reason": "no budget"}}).expect(200)
	if rej.String("status") != "proposal_rejected" || rej.String("statusReason") != "no budget" {
		t.Errorf("rejected proposal: %s", rej.Body)
	}
}

// A member's new batch is a private draft until the proposer submits it.
func TestHTTPProposalDraft(t *testing.T) {
	w := setup(t)
	d := w.do(t, call{token: w.mem, method: "POST", path: w.path("/teams/{}/batches", w.teamID), body: map[string]any{"title": "Draft"}}).expect(201)
	if d.String("status") != "proposal_draft" || d.String("origin") != "proposed" {
		t.Fatalf("created: %s", d.Body)
	}
	bp := w.path("/batches/{}", d.String("id"))
	events := func(token string) int { // events of the draft in the team audit log
		n := 0
		for _, ev := range w.do(t, call{token: token, method: "GET", path: w.path("/teams/{}/audit", w.teamID)}).expect(200).Items() {
			if ev.(map[string]any)["batchId"] == d.String("id") {
				n++
			}
		}
		return n
	}

	// Only the proposer and system admins see it; team admins and members get 404, lists leave it out.
	for _, tok := range []string{w.adm, w.appr, w.outsider} {
		w.do(t, call{token: tok, method: "GET", path: bp}).expect(404, "not_found")
		w.do(t, call{token: tok, method: "GET", path: bp + "/items"}).expect(404, "not_found")
		w.do(t, call{token: tok, method: "POST", path: bp + "/items", body: itemBody("x")}).expect(404, "not_found")
		if n := len(w.do(t, call{token: tok, method: "GET", path: "/api/v1/batches"}).expect(200).Items()); n != 0 {
			t.Errorf("a draft is listed for another user: %d", n)
		}
	}
	if n := events(w.adm); n != 0 {
		t.Errorf("a draft's audit events reach the team audit log: %d", n)
	}
	for _, tok := range []string{w.mem, w.root} {
		w.do(t, call{token: tok, method: "GET", path: bp}).expect(200)
		if n := len(w.do(t, call{token: tok, method: "GET", path: "/api/v1/batches"}).expect(200).Items()); n != 1 {
			t.Errorf("draft not listed for its reader: %d", n)
		}
	}
	tasks := w.do(t, call{token: w.mem, method: "GET", path: "/api/v1/me/tasks"}).expect(200)
	if n := len(tasks.JSON()["proposalDrafts"].([]any)); n != 1 {
		t.Errorf("proposalDrafts = %d", n)
	}

	// The proposer edits the draft and its items.
	d = w.do(t, call{token: w.mem, method: "PATCH", path: bp, ifMatch: d.ETag(), body: map[string]any{"title": "Draft 2"}}).expect(200)
	it := w.do(t, call{token: w.mem, method: "POST", path: bp + "/items", body: itemBody("a")}).expect(201)
	w.do(t, call{token: w.mem, method: "PUT", path: w.path("/items/{}", it.String("id")), ifMatch: it.ETag(), body: itemBody("a2")}).expect(200)
	d = w.do(t, call{token: w.mem, method: "GET", path: bp}).expect(200)

	// A system admin is read-only.
	w.do(t, call{token: w.root, method: "PATCH", path: bp, ifMatch: d.ETag(), body: map[string]any{"title": "x"}}).expect(403, "forbidden")
	w.do(t, call{token: w.root, method: "POST", path: bp + "/items", body: itemBody("x")}).expect(403, "forbidden")
	w.do(t, call{token: w.root, method: "PUT", path: w.path("/items/{}", it.String("id")), ifMatch: it.ETag(), body: itemBody("x")}).expect(403, "forbidden")
	w.do(t, call{token: w.root, method: "DELETE", path: w.path("/items/{}", it.String("id")), ifMatch: it.ETag()}).expect(403, "forbidden")
	w.do(t, call{token: w.root, method: "POST", path: bp + "/submit_proposal", ifMatch: d.ETag()}).expect(403, "forbidden")
	w.do(t, call{token: w.root, method: "DELETE", path: bp, ifMatch: d.ETag()}).expect(403, "forbidden")
	w.do(t, call{token: w.root, method: "POST", path: bp + "/transitions", ifMatch: d.ETag(), body: map[string]any{"action": "cancel", "reason": "x"}}).expect(409, "invalid_transition")
	w.do(t, call{token: w.mem, method: "POST", path: bp + "/transitions", ifMatch: d.ETag(), body: map[string]any{"action": "withdraw_proposal"}}).expect(409, "invalid_transition")

	// Stale versions conflict, and a draft without items cannot be submitted.
	w.do(t, call{token: w.mem, method: "POST", path: bp + "/submit_proposal", ifMatch: `"1"`}).expect(412, "version_conflict")
	w.do(t, call{token: w.mem, method: "DELETE", path: bp, ifMatch: `"1"`}).expect(412, "version_conflict")
	empty := w.do(t, call{token: w.mem, method: "POST", path: w.path("/teams/{}/batches", w.teamID), body: map[string]any{"title": "Empty"}}).expect(201)
	w.do(t, call{token: w.mem, method: "POST", path: w.path("/batches/{}", empty.String("id")) + "/submit_proposal", ifMatch: empty.ETag()}).expect(422, "no_pending_items")

	// Delete: hard delete, 204, the batch and its items are gone and the audit log keeps the content.
	w.do(t, call{token: w.mem, method: "DELETE", path: bp, ifMatch: d.ETag()}).expect(204)
	w.do(t, call{token: w.mem, method: "GET", path: bp}).expect(404, "not_found")
	w.do(t, call{token: w.mem, method: "DELETE", path: w.path("/items/{}", it.String("id")), ifMatch: it.ETag()}).expect(404, "not_found")
	if n := events(w.adm); n != 0 {
		t.Errorf("a deleted draft's audit events reach team admins: %d", n)
	}

	// Submitted proposals cannot be deleted, and nobody but the proposer submits or deletes.
	w.do(t, call{token: w.mem, method: "POST", path: w.path("/batches/{}", empty.String("id")) + "/items", body: itemBody("b")}).expect(201)
	empty = w.do(t, call{token: w.mem, method: "GET", path: w.path("/batches/{}", empty.String("id"))}).expect(200)
	ep := w.path("/batches/{}", empty.String("id"))
	sub := w.do(t, call{token: w.mem, method: "POST", path: ep + "/submit_proposal", ifMatch: empty.ETag()}).expect(200)
	w.do(t, call{token: w.adm, method: "POST", path: ep + "/submit_proposal", ifMatch: sub.ETag()}).expect(403, "forbidden")
	w.do(t, call{token: w.adm, method: "DELETE", path: ep, ifMatch: sub.ETag()}).expect(403, "forbidden")
	w.do(t, call{token: w.mem, method: "POST", path: ep + "/submit_proposal", ifMatch: sub.ETag()}).expect(409, "invalid_transition")
	w.do(t, call{token: w.mem, method: "DELETE", path: ep, ifMatch: sub.ETag()}).expect(409, "invalid_transition")
	w.do(t, call{token: w.adm, method: "GET", path: ep}).expect(200)
}

// A proposal draft has no number; the number is assigned on submit, so deleted drafts leave no gap.
func TestHTTPProposalDraftNumbering(t *testing.T) {
	w := setup(t)
	create := func(title string) *result {
		return w.do(t, call{token: w.mem, method: "POST", path: w.path("/teams/{}/batches", w.teamID), body: map[string]any{"title": title}}).expect(201)
	}
	a := create("A")
	if v, ok := a.JSON()["number"]; !ok || v != nil {
		t.Fatalf("a draft has number %v", v)
	}
	w.do(t, call{token: w.mem, method: "DELETE", path: w.path("/batches/{}", a.String("id")), ifMatch: a.ETag()}).expect(204)

	b := create("B")
	bp := w.path("/batches/{}", b.String("id"))
	w.do(t, call{token: w.mem, method: "POST", path: bp + "/items", body: itemBody("x")}).expect(201)
	b = w.do(t, call{token: w.mem, method: "GET", path: bp}).expect(200)
	sub := w.do(t, call{token: w.mem, method: "POST", path: bp + "/submit_proposal", ifMatch: b.ETag()}).expect(200)
	if n := sub.JSON()["number"]; n != float64(1) {
		t.Errorf("number after submit = %v, want 1", n)
	}
}

// Visibility through the HTTP layer.
func TestHTTPVisibility(t *testing.T) {
	w := setup(t)
	id, _ := w.openBatch(t, "Hidden round")
	bp := w.path("/batches/{}", id)
	cur := w.do(t, call{token: w.adm, method: "GET", path: w.path("/teams/{}", w.teamID)}).expect(200)
	w.do(t, call{token: w.adm, method: "PATCH", path: w.path("/teams/{}", w.teamID), ifMatch: cur.ETag(), body: map[string]any{"visibility": "members"}}).expect(200)

	// The team itself is hidden from non-members too.
	teamIn := func(token string) bool {
		for _, it := range w.do(t, call{token: token, method: "GET", path: "/api/v1/teams"}).expect(200).Items() {
			if it.(map[string]any)["id"] == w.teamID {
				return true
			}
		}
		return false
	}
	if teamIn(w.outsider) || !teamIn(w.mem) || !teamIn(w.adm) {
		t.Error("members-only team must be listed for members and admins, not for the outsider")
	}
	w.do(t, call{token: w.outsider, method: "GET", path: w.path("/teams/{}", w.teamID)}).expect(404, "not_found")
	w.do(t, call{token: w.outsider, method: "GET", path: bp}).expect(404, "not_found")
	w.do(t, call{token: w.outsider, method: "GET", path: bp + "/items"}).expect(404, "not_found")
	w.do(t, call{token: w.outsider, method: "GET", path: "/api/v1/audit?objectType=batch&objectId=" + id}).expect(404, "not_found")
	if n := len(w.do(t, call{token: w.outsider, method: "GET", path: "/api/v1/batches"}).expect(200).Items()); n != 0 {
		t.Errorf("outsider sees %d batches", n)
	}
	if n := len(w.do(t, call{token: w.mem, method: "GET", path: "/api/v1/batches"}).expect(200).Items()); n != 1 {
		t.Errorf("member sees %d batches", n)
	}
	// A batch override can make one batch public again.
	b := w.do(t, call{token: w.adm, method: "GET", path: bp}).expect(200)
	w.do(t, call{token: w.adm, method: "PATCH", path: bp, ifMatch: b.ETag(), body: map[string]any{"visibilityOverride": "public"}}).expect(200)
	w.do(t, call{token: w.outsider, method: "GET", path: bp}).expect(200)
}

// GET /batches?teamId= on a team the caller cannot see is empty like an unknown team, even when the
// team has a public batch, which the unfiltered list still shows (#96).
func TestHTTPHiddenTeamBatchFilter(t *testing.T) {
	w := setup(t)
	id, _ := w.openBatch(t, "Hidden filter round")
	bp := w.path("/batches/{}", id)
	cur := w.do(t, call{token: w.adm, method: "GET", path: w.path("/teams/{}", w.teamID)}).expect(200)
	w.do(t, call{token: w.adm, method: "PATCH", path: w.path("/teams/{}", w.teamID), ifMatch: cur.ETag(), body: map[string]any{"visibility": "members"}}).expect(200)

	count := func(token, query string) int {
		return len(w.do(t, call{token: token, method: "GET", path: "/api/v1/batches" + query}).expect(200).Items())
	}
	filtered := "?teamId=" + w.teamID
	if n := count(w.outsider, filtered); n != 0 {
		t.Errorf("hidden team without a public batch: outsider sees %d", n)
	}
	b := w.do(t, call{token: w.adm, method: "GET", path: bp}).expect(200)
	w.do(t, call{token: w.adm, method: "PATCH", path: bp, ifMatch: b.ETag(), body: map[string]any{"visibilityOverride": "public"}}).expect(200)
	if n := count(w.outsider, filtered); n != 0 {
		t.Errorf("hidden team with a public batch: outsider sees %d", n)
	}
	if n := count(w.outsider, "?teamId=0123456789abcdef01234567"); n != 0 {
		t.Errorf("unknown team: outsider sees %d", n)
	}
	if n := count(w.outsider, ""); n != 1 {
		t.Errorf("unfiltered list: outsider sees %d, want the public batch", n)
	}
	if n := count(w.mem, filtered); n != 1 {
		t.Errorf("member with the filter sees %d", n)
	}
}

// Team writes on a members-only team: 404 for callers who cannot see it (like a missing team), 403
// for callers who can see it but lack the permission.
func TestHTTPHiddenTeamWrites(t *testing.T) {
	w := setup(t)
	team := w.path("/teams/{}", w.teamID)
	cur := w.do(t, call{token: w.adm, method: "GET", path: team}).expect(200)
	cur = w.do(t, call{token: w.adm, method: "PATCH", path: team, ifMatch: cur.ETag(), body: map[string]any{"visibility": "members"}}).expect(200)
	sg := w.do(t, call{token: w.adm, method: "POST", path: team + "/subgroups", ifMatch: cur.ETag(), body: map[string]any{"name": "Hardware"}}).expect(200)
	sgID := sg.JSON()["subgroups"].([]any)[0].(map[string]any)["id"].(string)
	ver := sg.ETag()
	buyer := w.userWithRoles(t, "buyer", false, []string{"purchaser"}) // sees every team, member of none
	recv := w.userWithRoles(t, "recv", false, []string{"receiver"})    // likewise

	writes := func(teamPath string) []call {
		return []call{
			{method: "PATCH", path: teamPath, ifMatch: ver, body: map[string]any{"name": "Renamed"}},
			{method: "PATCH", path: teamPath, ifMatch: ver, body: map[string]any{"archived": true}},
			{method: "POST", path: teamPath + "/members", body: map[string]any{"userId": w.memID, "role": "admin"}},
			{method: "PATCH", path: teamPath + "/members/" + w.apprID, ifMatch: `"1"`, body: map[string]any{"manualRole": "admin"}},
			{method: "DELETE", path: teamPath + "/members/" + w.apprID, ifMatch: `"1"`},
			{method: "POST", path: teamPath + "/subgroups", ifMatch: ver, body: map[string]any{"name": "Software"}},
			{method: "PATCH", path: teamPath + "/subgroups/" + sgID, ifMatch: ver, body: map[string]any{"active": false}},
			{method: "POST", path: teamPath + "/batches", body: map[string]any{"title": "Sneaky"}},
		}
	}
	for _, c := range writes(team) {
		c.token = w.outsider
		w.do(t, c).expect(404, "not_found")
		c.token = buyer
		w.do(t, c).expect(403, "forbidden")
		c.token = recv
		w.do(t, c).expect(403, "forbidden")
	}
	for _, c := range writes(w.path("/teams/{}", "000000000000000000000000")) {
		c.token = w.outsider
		w.do(t, c).expect(404, "not_found")
	}
	// A member who can see the team but is not its admin still gets 403 on admin writes, and keeps
	// the writes members may make.
	w.do(t, call{token: w.mem, method: "PATCH", path: team, ifMatch: ver, body: map[string]any{"name": "Renamed"}}).expect(403, "forbidden")
	w.do(t, call{token: w.mem, method: "POST", path: team + "/subgroups", ifMatch: ver, body: map[string]any{"name": "Software"}}).expect(403, "forbidden")
	w.do(t, call{token: w.mem, method: "POST", path: team + "/members", body: map[string]any{"userId": w.apprID, "role": "admin"}}).expect(403, "forbidden")
	memVer := ""
	for _, it := range w.do(t, call{token: w.mem, method: "GET", path: team + "/members"}).expect(200).Items() {
		if m := it.(map[string]any); m["userId"] == w.memID {
			memVer = fmt.Sprintf(`"%v"`, m["version"])
		}
	}
	w.do(t, call{token: w.mem, method: "PATCH", path: team + "/members/" + w.memID, ifMatch: memVer, body: map[string]any{"defaultSubgroupId": sgID}}).expect(200)
	w.do(t, call{token: w.mem, method: "POST", path: team + "/batches", body: map[string]any{"title": "Please buy", "propose": true}}).expect(201)
	// System admins are unaffected.
	ver = w.do(t, call{token: w.root, method: "PATCH", path: team, ifMatch: ver, body: map[string]any{"name": "Renamed"}}).expect(200).ETag()

	// An archived hidden team is still 404 for outsiders, not 422 team_archived.
	ver = w.do(t, call{token: w.root, method: "PATCH", path: team, ifMatch: ver, body: map[string]any{"archived": true}}).expect(200).ETag()
	for _, c := range writes(team) {
		c.token = w.outsider
		w.do(t, c).expect(404, "not_found")
	}
}

// Cursor pagination rules (CONTRIBUTING.md, "HTTP API conventions").
func TestHTTPPagination(t *testing.T) {
	w := setup(t)
	for _, n := range []string{"one", "two", "three"} {
		w.do(t, call{token: w.adm, method: "POST", path: w.path("/teams/{}/batches", w.teamID), body: map[string]any{"title": n}}).expect(201)
	}
	bad := w.do(t, call{token: w.adm, method: "GET", path: "/api/v1/batches?limit=abc", skipRequestValidation: true}).expect(400, "invalid_request")
	if f := bad.fieldCodes(); f["limit"] != "out_of_range" {
		t.Errorf("limit error fields = %v", f)
	}
	w.do(t, call{token: w.adm, method: "GET", path: "/api/v1/batches?limit=0", skipRequestValidation: true}).expect(400, "invalid_request")
	w.do(t, call{token: w.adm, method: "GET", path: "/api/v1/batches?limit=1000", skipRequestValidation: true}).expect(200) // clamped to 100

	seen := map[string]bool{}
	cursor, pages := "", 0
	for {
		path := "/api/v1/batches?limit=2"
		if cursor != "" {
			path += "&cursor=" + cursor
		}
		pg := w.do(t, call{token: w.adm, method: "GET", path: path}).expect(200)
		for _, it := range pg.Items() {
			id := it.(map[string]any)["id"].(string)
			if seen[id] {
				t.Fatalf("batch %s returned twice", id)
			}
			seen[id] = true
		}
		pages++
		next, _ := pg.JSON()["nextCursor"].(string)
		if next == "" {
			break
		}
		cursor = next
	}
	if len(seen) != 3 || pages != 2 {
		t.Errorf("seen %d batches in %d pages, want 3 in 2", len(seen), pages)
	}

	// Unpaginated lists are a plain {items} object.
	for _, p := range []string{"/api/v1/teams", w.path("/teams/{}/members", w.teamID)} {
		body := w.do(t, call{token: w.adm, method: "GET", path: p}).expect(200).JSON()
		if _, has := body["nextCursor"]; has || body["items"] == nil || len(body) != 1 {
			t.Errorf("%s is not a plain {items} list: %v", p, body)
		}
	}
}

func TestHTTPAuditPagination(t *testing.T) {
	w := setup(t)
	id, _ := w.openBatch(t, "Audited")
	bp := w.path("/batches/{}", id)
	for _, n := range []string{"a", "b", "c"} {
		w.do(t, call{token: w.mem, method: "POST", path: bp + "/items", body: itemBody(n)}).expect(201)
	}
	collect := func(path string) []map[string]any {
		var all []map[string]any
		cursor := ""
		for i := 0; i < 20; i++ {
			p := path + "&limit=3"
			if cursor != "" {
				p += "&cursor=" + cursor
			}
			pg := w.do(t, call{token: w.mem, method: "GET", path: p}).expect(200)
			for _, e := range pg.Items() {
				all = append(all, e.(map[string]any))
			}
			if cursor, _ = pg.JSON()["nextCursor"].(string); cursor == "" {
				return all
			}
		}
		t.Fatal("pagination did not terminate")
		return nil
	}
	evs := collect("/api/v1/audit?objectType=batch&objectId=" + id)
	// created, assignments, deadline update, open, + 3 item.created
	if len(evs) < 7 {
		t.Fatalf("timeline has %d events", len(evs))
	}
	var sawItem bool
	for i, e := range evs {
		if e["action"] == "item.created" {
			sawItem = true
		}
		if i > 0 && evs[i-1]["id"] == e["id"] {
			t.Fatal("duplicate event across pages")
		}
	}
	if !sawItem {
		t.Error("batch timeline must include item events")
	}
	if e0 := evs[0]; e0["action"] != "batch.created" {
		t.Errorf("batch timeline should be oldest first, got %v", e0["action"])
	}

	// order=desc pages through the same events, newest first.
	desc := collect("/api/v1/audit?order=desc&objectType=batch&objectId=" + id)
	if len(desc) != len(evs) {
		t.Fatalf("desc timeline has %d events, want %d", len(desc), len(evs))
	}
	for i := range evs {
		if desc[i]["id"] != evs[len(evs)-1-i]["id"] {
			t.Fatalf("desc event %d is not the reverse of asc", i)
		}
	}
	w.do(t, call{token: w.mem, method: "GET", path: "/api/v1/audit?order=sideways&objectType=batch&objectId=" + id, skipRequestValidation: true}).expect(400, "invalid_request")

	w.do(t, call{token: w.mem, method: "GET", path: w.path("/teams/{}/audit", w.teamID)}).expect(403, "forbidden")
	w.do(t, call{token: w.adm, method: "GET", path: w.path("/teams/{}/audit", w.teamID) + "?limit=2"}).expect(200)
	w.do(t, call{token: w.adm, method: "GET", path: w.path("/teams/{}/audit", w.teamID) + "?limit=x", skipRequestValidation: true}).expect(400, "invalid_request")
}

// The decisions of one review request are one operation: they share an operationId, no page splits them, and item
// events name their item (#154).
func TestHTTPAuditOperations(t *testing.T) {
	w := setup(t)
	id, _ := w.openBatch(t, "Grouped")
	bp := w.path("/batches/{}", id)
	names := []string{"a", "b", "c", "d"}
	decisions := []map[string]any{}
	for _, n := range names {
		it := w.do(t, call{token: w.mem, method: "POST", path: bp + "/items", body: itemBody(n)}).expect(201)
		decisions = append(decisions, map[string]any{"itemId": it.String("id"), "decision": "return", "comment": "too expensive", "version": w.itemVersion(t, id, it.String("id"))})
	}
	b := w.do(t, call{token: w.adm, method: "GET", path: bp}).expect(200)
	w.do(t, call{token: w.adm, method: "POST", path: bp + "/transitions", ifMatch: b.ETag(), body: map[string]any{"action": "close"}}).expect(200)
	w.do(t, call{token: w.appr, method: "POST", path: bp + "/reviews", body: map[string]any{"decisions": decisions}}).expect(200)

	for _, order := range []string{"asc", "desc"} {
		total, returned, cursor := 0, 0, ""
		seen := map[any]bool{}
		for {
			pg := w.do(t, call{token: w.mem, method: "GET", path: "/api/v1/audit?limit=2&order=" + order + "&objectType=batch&objectId=" + id + cursor}).expect(200)
			inPage, ops := []string{}, map[any]bool{}
			for _, e := range pg.Items() {
				ev := e.(map[string]any)
				if seen[ev["id"]] {
					t.Fatalf("%s: duplicate event across pages", order)
				}
				seen[ev["id"]] = true
				total++
				switch ev["action"] {
				case "item.created":
					if ev["operationId"] != nil || ev["item"] == nil {
						t.Errorf("%s: single event = %v", order, ev)
					}
				case "item.returned":
					inPage = append(inPage, ev["item"].(map[string]any)["name"].(string))
					ops[ev["operationId"]] = true
				}
			}
			if len(inPage) > 0 {
				returned += len(inPage)
				if len(inPage) != len(names) || len(ops) != 1 || ops[nil] {
					t.Errorf("%s: returned items in one page = %v, operations = %v", order, inPage, ops)
				}
			}
			next, _ := pg.JSON()["nextCursor"].(string)
			if next == "" {
				break
			}
			cursor = "&cursor=" + next
		}
		all := w.do(t, call{token: w.mem, method: "GET", path: "/api/v1/audit?limit=100&objectType=batch&objectId=" + id}).expect(200)
		if returned != len(names) || total != len(all.Items()) {
			t.Errorf("%s: %d returned, %d events in pages, want %d and %d", order, returned, total, len(names), len(all.Items()))
		}
	}
}

// A batch holds at most MaxItemsPerBatch non-withdrawn items.
func TestHTTPBatchItemLimit(t *testing.T) {
	w := setup(t)
	old := service.MaxItemsPerBatch
	service.MaxItemsPerBatch = 2
	defer func() { service.MaxItemsPerBatch = old }()

	id, _ := w.openBatch(t, "Capped")
	bp := w.path("/batches/{}", id)
	a := w.do(t, call{token: w.mem, method: "POST", path: bp + "/items", body: itemBody("a")}).expect(201)
	w.do(t, call{token: w.mem, method: "POST", path: bp + "/items", body: itemBody("b")}).expect(201)
	w.do(t, call{token: w.mem, method: "POST", path: bp + "/items", body: itemBody("c")}).expect(422, "batch_item_limit")
	// Withdrawn items do not count.
	w.do(t, call{token: w.mem, method: "POST", path: w.path("/items/{}", a.String("id")) + "/withdraw", ifMatch: a.ETag()}).expect(200)
	w.do(t, call{token: w.mem, method: "POST", path: bp + "/items", body: itemBody("c")}).expect(201)
}

func TestHTTPDeleteItem(t *testing.T) {
	w := setup(t)
	id, _ := w.openBatch(t, "Delete round")
	bp := w.path("/batches/{}", id)
	it := w.do(t, call{token: w.mem, method: "POST", path: bp + "/items", body: itemBody("gone")}).expect(201)
	ip := w.path("/items/{}", it.String("id"))
	w.do(t, call{token: w.mem, method: "DELETE", path: ip, skipRequestValidation: true}).expect(428, "if_match_required")
	w.do(t, call{token: w.mem, method: "DELETE", path: ip, ifMatch: it.ETag()}).expect(204)
	if n := len(w.do(t, call{token: w.mem, method: "GET", path: bp + "/items"}).expect(200).Items()); n != 0 {
		t.Fatalf("items after delete = %d", n)
	}
}

// A review batch is all-or-nothing on item versions: a stale item writes nothing and is named in details.items;
// a decision without a version fails the whole request with 428.
func TestHTTPReviewItemVersions(t *testing.T) {
	w := setup(t)
	id, _ := w.openBatch(t, "Versions")
	bp := w.path("/batches/{}", id)
	a := w.do(t, call{token: w.mem, method: "POST", path: bp + "/items", body: itemBody("a")}).expect(201)
	b := w.do(t, call{token: w.mem, method: "POST", path: bp + "/items", body: itemBody("b")}).expect(201)
	ver := w.do(t, call{token: w.adm, method: "GET", path: bp}).ETag()
	w.do(t, call{token: w.adm, method: "POST", path: bp + "/transitions", ifMatch: ver, body: map[string]any{"action": "close"}}).expect(200)
	rp := bp + "/reviews"
	d := func(it *result, version int) map[string]any {
		return map[string]any{"itemId": it.String("id"), "decision": "approve", "version": version}
	}
	va, vb := w.itemVersion(t, id, a.String("id")), w.itemVersion(t, id, b.String("id"))

	// Missing version: 428 for the whole request.
	w.do(t, call{token: w.appr, method: "POST", path: rp, skipRequestValidation: true, body: map[string]any{"decisions": []map[string]any{
		d(a, va), {"itemId": b.String("id"), "decision": "approve"}}}}).expect(428, "if_match_required")

	// One stale item: nothing is written and details.items names it.
	res := w.do(t, call{token: w.appr, method: "POST", path: rp, body: map[string]any{"decisions": []map[string]any{d(a, va), d(b, vb+5)}}}).expect(412, "version_conflict")
	items, _ := res.JSON()["error"].(map[string]any)["details"].(map[string]any)["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("details.items = %v", items)
	}
	for i, want := range []bool{false, true} {
		if got := items[i].(map[string]any)["stale"]; got != want {
			t.Errorf("items[%d].stale = %v, want %v", i, got, want)
		}
	}
	if items[1].(map[string]any)["itemId"] != b.String("id") {
		t.Errorf("stale item = %v", items[1])
	}
	for _, it := range []*result{a, b} {
		if got := w.item(t, id, it.String("id")); got["status"] != "pending" || int(got["version"].(float64)) != w.itemVersion(t, id, it.String("id")) {
			t.Errorf("item changed by a failed batch: %v", got)
		}
	}
	if got := w.itemVersion(t, id, a.String("id")); got != va {
		t.Errorf("item a version %d, want %d (nothing written)", got, va)
	}

	// Current versions: applied.
	w.do(t, call{token: w.appr, method: "POST", path: rp, body: map[string]any{"decisions": []map[string]any{d(a, va), d(b, vb)}}}).expect(200)
}

// Deleting an item clears the relation of the items that relate to it (#192).
func TestHTTPDeleteRelatedItem(t *testing.T) {
	w := setup(t)
	id, _ := w.openBatch(t, "Round 1")
	items := w.path("/batches/{}/items", id)
	a := w.do(t, call{token: w.mem, method: "POST", path: items, body: itemBody("a")}).expect(201)
	body := itemBody("b")
	body["relatedItemId"] = a.String("id")
	b := w.do(t, call{token: w.mem, method: "POST", path: items, body: body}).expect(201)

	w.do(t, call{token: w.mem, method: "DELETE", path: w.path("/items/{}", a.String("id")), ifMatch: a.ETag()}).expect(204)
	if left := w.item(t, id, b.String("id")); left["relatedItemId"] != nil || left["version"] != b.JSON()["version"].(float64)+1 {
		t.Errorf("related item = %v", left)
	}
	found := map[string]any{}
	for _, ev := range w.do(t, call{token: w.mem, method: "GET", path: "/api/v1/audit?objectType=batch&objectId=" + id}).expect(200).Items() {
		found[ev.(map[string]any)["action"].(string)] = ev.(map[string]any)["objectId"]
	}
	if found["item.deleted"] != a.String("id") || found["item.relation_cleared"] != b.String("id") {
		t.Errorf("audit events = %v", found)
	}
}
