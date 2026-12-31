package app

import (
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// auditCount counts the audit events recorded for one object.
func (w *world) auditCount(t *testing.T, objectType, objectID string) int64 {
	t.Helper()
	n, err := w.st.DB.Collection("auditEvents").CountDocuments(t.Context(), bson.D{{Key: "objectType", Value: objectType}, {Key: "objectId", Value: objectID}})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// expectNoop checks that an unchanged PUT kept the ETag and recorded no audit event.
func (w *world) expectNoop(t *testing.T, r *result, etag, objectType, objectID string, audits int64) {
	t.Helper()
	if got := r.ETag(); got != etag {
		t.Errorf("no-op changed the ETag: %s -> %s", etag, got)
	}
	if n := w.auditCount(t, objectType, objectID); n != audits {
		t.Errorf("no-op audit events = %d, want %d", n, audits)
	}
}

// Assignments are sets: the same ids in another order, or with duplicates, change nothing.
func TestHTTPAssignmentsNoop(t *testing.T) {
	w := setup(t)
	id, b := w.openBatch(t, "Noop")
	p := w.path("/batches/{}", id) + "/assignments"
	stale := b.ETag()
	b = w.do(t, call{token: w.adm, method: "PUT", path: p, ifMatch: stale, body: map[string]any{
		"approvers": []string{w.apprID, w.memID}, "purchasers": []string{}}}).expect(200)
	if b.ETag() == stale {
		t.Fatal("a real change must bump the version")
	}
	audits := w.auditCount(t, "batch", id)
	if audits == 0 {
		t.Fatal("expected audit events before the no-op")
	}
	same := map[string]any{"approvers": []string{w.memID, w.apprID, w.memID}, "purchasers": []string{}}
	w.do(t, call{token: w.adm, method: "PUT", path: p, ifMatch: stale, body: same}).expect(412, "version_conflict")
	r := w.do(t, call{token: w.adm, method: "PUT", path: p, ifMatch: b.ETag(), body: same}).expect(200)
	w.expectNoop(t, r, b.ETag(), "batch", id, audits)
	if a, _ := r.JSON()["assignments"].(map[string]any); len(a["approvers"].([]any)) != 2 {
		t.Errorf("no-op response assignments: %s", r.Body)
	}
}

// A vendor PUT is compared after normalisation (trimmed name, deduplicated aliases, upper-case currency).
func TestHTTPVendorReplaceNoop(t *testing.T) {
	w := setup(t)
	v := w.do(t, call{token: w.root, method: "POST", path: "/api/v1/vendors", body: map[string]any{
		"name": "Noop Co", "aliases": []string{"NC", "Noop"}, "defaultCurrency": "TWD"}}).expect(201)
	id := v.String("id")
	p := w.path("/vendors/{}", id)
	stale := v.ETag()
	v = w.do(t, call{token: w.root, method: "PUT", path: p, ifMatch: stale, body: map[string]any{
		"name": "Noop Co", "aliases": []string{"NC", "Noop"}, "defaultCurrency": "TWD", "notes": "changed", "active": true}}).expect(200)
	if v.ETag() == stale || w.auditCount(t, "vendor", id) != 2 {
		t.Fatalf("a real change must bump the version and audit (ETag %s)", v.ETag())
	}
	same := map[string]any{"name": " Noop Co ", "aliases": []string{"NC", " nc ", "Noop", ""}, "defaultCurrency": "twd", "notes": "changed", "active": true}
	w.do(t, call{token: w.root, method: "PUT", path: p, ifMatch: stale, body: same}).expect(412, "version_conflict")
	r := w.do(t, call{token: w.root, method: "PUT", path: p, ifMatch: v.ETag(), body: same}).expect(200)
	w.expectNoop(t, r, v.ETag(), "vendor", id, 2)
}

// Role mappings record no audit events; a no-op keeps the version.
func TestHTTPRoleMappingReplaceNoop(t *testing.T) {
	w := setup(t)
	base := "/api/v1/admin/role-mappings"
	rule := map[string]any{"claim": "groups", "pattern": "/teams/*/members", "team": "$1", "role": "member", "enabled": true, "description": "all members"}
	created := w.do(t, call{token: w.root, method: "POST", path: base, body: rule}).expect(201)
	p := base + "/" + created.String("id")
	stale := created.ETag()
	rule["description"] = "changed"
	upd := w.do(t, call{token: w.root, method: "PUT", path: p, ifMatch: stale, body: rule}).expect(200)
	if upd.ETag() == stale {
		t.Fatal("a real change must bump the version")
	}
	w.do(t, call{token: w.root, method: "PUT", path: p, ifMatch: stale, body: rule}).expect(412, "version_conflict")
	r := w.do(t, call{token: w.root, method: "PUT", path: p, ifMatch: upd.ETag(), body: rule}).expect(200)
	if r.ETag() != upd.ETag() {
		t.Errorf("no-op changed the ETag: %s -> %s", upd.ETag(), r.ETag())
	}
}

// Rates are compared as decimals: "0.50" is the stored "0.5".
func TestHTTPReferenceRateNoop(t *testing.T) {
	w := setup(t)
	p := "/api/v1/reference-rates/TWD"
	stale := w.do(t, call{token: w.root, method: "PUT", path: p, ifNoneMatch: "*", body: map[string]any{"rateToBase": "0.4"}}).expect(201).ETag()
	rate := w.do(t, call{token: w.root, method: "PUT", path: p, ifMatch: stale, body: map[string]any{"rateToBase": "0.5"}}).expect(200)
	if rate.ETag() == stale || w.auditCount(t, "reference_rate", "TWD") != 2 {
		t.Fatalf("a real change must bump the version and audit (ETag %s)", rate.ETag())
	}
	same := map[string]any{"rateToBase": "0.50"}
	w.do(t, call{token: w.root, method: "PUT", path: p, ifMatch: stale, body: same}).expect(412, "version_conflict")
	r := w.do(t, call{token: w.root, method: "PUT", path: p, ifMatch: rate.ETag(), body: same}).expect(200)
	w.expectNoop(t, r, rate.ETag(), "reference_rate", "TWD", 2)
	if r.String("rateToBase") != "0.5" {
		t.Errorf("no-op response rate: %s", r.Body)
	}
}

// putEachChange PUTs each variant of base in turn (and base again after it),
// expecting every variant to be a real change: a new ETag and, when objectType
// is set, one more audit event. It returns the last ETag.
func (w *world) putEachChange(t *testing.T, token, path, etag string, base map[string]any, variants map[string]func(map[string]any), objectType, objectID string) string {
	t.Helper()
	for name, change := range variants {
		body := map[string]any{}
		for k, v := range base {
			body[k] = v
		}
		change(body)
		before := w.auditCount(t, objectType, objectID)
		r := w.do(t, call{token: token, method: "PUT", path: path, ifMatch: etag, body: body}).expect(200)
		if r.ETag() == etag {
			t.Errorf("%s: change kept the ETag %s", name, etag)
		}
		if objectType != "" && w.auditCount(t, objectType, objectID) != before+1 {
			t.Errorf("%s: change recorded no audit event", name)
		}
		etag = w.do(t, call{token: token, method: "PUT", path: path, ifMatch: r.ETag(), body: base}).expect(200).ETag()
	}
	return etag
}

// Every field the assignments request sets is part of the comparison.
func TestHTTPAssignmentsEachFieldChanges(t *testing.T) {
	w := setup(t)
	buyer := w.userWithRoles(t, "buyer", false, []string{"purchaser"})
	buyerID := w.do(t, call{token: buyer, method: "GET", path: "/api/v1/me"}).expect(200).String("id")
	id, b := w.openBatch(t, "Each")
	base := map[string]any{"approvers": []string{w.apprID}, "purchasers": []string{}}
	w.putEachChange(t, w.adm, w.path("/batches/{}", id)+"/assignments", b.ETag(), base, map[string]func(map[string]any){
		"approvers":  func(m map[string]any) { m["approvers"] = []string{w.apprID, w.memID} },
		"purchasers": func(m map[string]any) { m["purchasers"] = []string{buyerID} },
	}, "batch", id)
}

// Every field the vendor request sets is part of the comparison, including
// alias order and the case of the name (stored as typed, only trimmed).
func TestHTTPVendorEachFieldChanges(t *testing.T) {
	w := setup(t)
	base := map[string]any{"name": "Each Co", "aliases": []string{"E1", "E2"}, "defaultCurrency": "TWD",
		"website": "https://each.example.org", "notes": "n", "active": true}
	v := w.do(t, call{token: w.root, method: "POST", path: "/api/v1/vendors", body: base}).expect(201)
	id := v.String("id")
	w.putEachChange(t, w.root, w.path("/vendors/{}", id), v.ETag(), base, map[string]func(map[string]any){
		"name":            func(m map[string]any) { m["name"] = "Each Co 2" },
		"name case":       func(m map[string]any) { m["name"] = "EACH CO" },
		"alias added":     func(m map[string]any) { m["aliases"] = []string{"E1", "E2", "E3"} },
		"alias order":     func(m map[string]any) { m["aliases"] = []string{"E2", "E1"} },
		"defaultCurrency": func(m map[string]any) { m["defaultCurrency"] = "JPY" },
		"website":         func(m map[string]any) { m["website"] = "https://other.example.org" },
		"notes":           func(m map[string]any) { m["notes"] = "m" },
		"active":          func(m map[string]any) { m["active"] = false },
	}, "vendor", id)
}

// Every field the role mapping request sets is part of the comparison.
func TestHTTPRoleMappingEachFieldChanges(t *testing.T) {
	w := setup(t)
	base := map[string]any{"claim": "groups", "pattern": "/teams/*/members", "team": "$1", "role": "member", "enabled": true, "description": "d"}
	created := w.do(t, call{token: w.root, method: "POST", path: "/api/v1/admin/role-mappings", body: base}).expect(201)
	w.putEachChange(t, w.root, "/api/v1/admin/role-mappings/"+created.String("id"), created.ETag(), base, map[string]func(map[string]any){
		"claim":       func(m map[string]any) { m["claim"] = "roles" },
		"pattern":     func(m map[string]any) { m["pattern"] = "/teams/*/admins" },
		"team":        func(m map[string]any) { m["team"] = "team-$1" },
		"role":        func(m map[string]any) { m["role"] = "admin" },
		"enabled":     func(m map[string]any) { m["enabled"] = false },
		"description": func(m map[string]any) { m["description"] = "e" },
	}, "", "")
}
