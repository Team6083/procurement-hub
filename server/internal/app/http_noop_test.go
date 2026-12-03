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
	same := map[string]any{"approvers": []string{w.memID, w.apprID, w.memID}, "purchasers": []string{}}
	w.do(t, call{token: w.adm, method: "PUT", path: p, ifMatch: stale, body: same}).expect(409, "version_conflict")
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
	w.do(t, call{token: w.root, method: "PUT", path: p, ifMatch: stale, body: same}).expect(409, "version_conflict")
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
	w.do(t, call{token: w.root, method: "PUT", path: p, ifMatch: stale, body: rule}).expect(409, "version_conflict")
	r := w.do(t, call{token: w.root, method: "PUT", path: p, ifMatch: upd.ETag(), body: rule}).expect(200)
	if r.ETag() != upd.ETag() {
		t.Errorf("no-op changed the ETag: %s -> %s", upd.ETag(), r.ETag())
	}
}

// Rates are compared as decimals: "0.50" is the stored "0.5".
func TestHTTPReferenceRateNoop(t *testing.T) {
	w := setup(t)
	p := "/api/v1/reference-rates/TWD"
	stale := w.do(t, call{token: w.root, method: "PUT", path: p, body: map[string]any{"rateToBase": "0.4"}}).expect(201).ETag()
	rate := w.do(t, call{token: w.root, method: "PUT", path: p, ifMatch: stale, body: map[string]any{"rateToBase": "0.5"}}).expect(200)
	if rate.ETag() == stale || w.auditCount(t, "reference_rate", "TWD") != 2 {
		t.Fatalf("a real change must bump the version and audit (ETag %s)", rate.ETag())
	}
	same := map[string]any{"rateToBase": "0.50"}
	w.do(t, call{token: w.root, method: "PUT", path: p, ifMatch: stale, body: same}).expect(409, "version_conflict")
	r := w.do(t, call{token: w.root, method: "PUT", path: p, ifMatch: rate.ETag(), body: same}).expect(200)
	w.expectNoop(t, r, rate.ETag(), "reference_rate", "TWD", 2)
	if r.String("rateToBase") != "0.5" {
		t.Errorf("no-op response rate: %s", r.Body)
	}
}
