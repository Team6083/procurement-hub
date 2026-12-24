package app

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/team6083/procurement-hub/server/internal/partbook"
	"github.com/team6083/procurement-hub/server/internal/store"
)

func TestHTTPPartbook(t *testing.T) {
	w := setupWith(t, map[string]string{
		"PARTBOOK_URL": "https://partbook.example.org", "PARTBOOK_CLIENT_ID": "hub", "PARTBOOK_CLIENT_SECRET": "s",
	})
	w.partbook.Companies = []partbook.Company{
		{ID: "c1", Name: "Acme Parts", Website: "https://acme.example.org", IsSupplier: true},
		{ID: "c2", Name: "Beta Supply", IsSupplier: true},
		{ID: "c3", Name: "Gamma Maker", IsManufacturer: true},
		{ID: "c4", Name: "Delta", IsSupplier: true},
	}
	buyer := w.userWithRoles(t, "buyer", false, []string{"purchaser"})
	const vendors = "/api/v1/vendors"

	// Only purchasers and admins use the partbook endpoints.
	w.do(t, call{token: w.mem, method: "GET", path: "/api/v1/partbook/suppliers"}).expect(403, "forbidden")
	w.do(t, call{token: w.mem, method: "POST", path: vendors + "/sync-partbook"}).expect(403, "forbidden")

	imp := w.do(t, call{token: buyer, method: "POST", path: vendors + "/import-from-partbook", body: map[string]any{"partbookCompanyId": "c1"}}).expect(201)
	if imp.String("name") != "Acme Parts" || imp.String("website") != "https://acme.example.org" || imp.String("partbookCompanyId") != "c1" || imp.JSON()["active"] != true {
		t.Errorf("imported vendor: %s", imp.Body)
	}
	w.do(t, call{token: buyer, method: "POST", path: vendors + "/import-from-partbook", body: map[string]any{"partbookCompanyId": "c1"}}).expect(422, "partbook_company_linked")
	w.do(t, call{token: buyer, method: "POST", path: vendors + "/import-from-partbook", body: map[string]any{"partbookCompanyId": "nope"}}).expect(422, "partbook_company_not_found")
	w.do(t, call{token: buyer, method: "POST", path: vendors + "/import-from-partbook", body: map[string]any{"partbookCompanyId": "c3"}}).expect(422, "partbook_not_supplier")

	// The list marks linked companies and pages by cursor.
	w.partbook.PageSize = 2
	p1 := w.do(t, call{token: buyer, method: "GET", path: "/api/v1/partbook/suppliers"}).expect(200)
	items := p1.Items()
	if len(items) != 2 || items[0].(map[string]any)["vendorId"] != imp.String("id") || items[1].(map[string]any)["vendorId"] != nil || p1.String("nextCursor") == "" {
		t.Errorf("suppliers page 1: %s", p1.Body)
	}
	p2 := w.do(t, call{token: buyer, method: "GET", path: "/api/v1/partbook/suppliers?cursor=" + p1.String("nextCursor")}).expect(200)
	if len(p2.Items()) != 1 || p2.JSON()["nextCursor"] != nil {
		t.Errorf("suppliers page 2: %s", p2.Body)
	}

	// A name that another vendor already uses stays vendor_name_taken.
	w.do(t, call{token: buyer, method: "POST", path: vendors, body: map[string]any{"name": "Beta Supply"}}).expect(201)
	w.do(t, call{token: buyer, method: "POST", path: vendors + "/import-from-partbook", body: map[string]any{"partbookCompanyId": "c2"}}).expect(422, "vendor_name_taken")

	// Linking through PUT takes name and website from partbook; a linked vendor's name is read-only.
	local := w.do(t, call{token: buyer, method: "POST", path: vendors, body: map[string]any{"name": "Delta Co", "aliases": []string{"DLT"}}}).expect(201)
	put := func(res *result, body map[string]any) *result {
		return w.do(t, call{token: buyer, method: "PUT", path: w.path("/vendors/{}", res.String("id")), ifMatch: res.ETag(), body: body})
	}
	linked := put(local, map[string]any{"name": "Whatever", "aliases": []string{"DLT"}, "active": true, "partbookCompanyId": "c4"}).expect(200)
	if linked.String("name") != "Delta" || linked.String("partbookCompanyId") != "c4" {
		t.Errorf("linked vendor: %s", linked.Body)
	}
	kept := put(linked, map[string]any{"name": "Renamed", "aliases": []string{"DLT"}, "active": true, "notes": "n", "partbookCompanyId": "c4"}).expect(200)
	if kept.String("name") != "Delta" || kept.String("notes") != "n" {
		t.Errorf("name must stay while linked: %s", kept.Body)
	}
	put(kept, map[string]any{"name": "Delta", "partbookCompanyId": "c1"}).expect(422, "partbook_company_linked")
	w.partbook.Err = partbook.ErrUpstream
	put(kept, map[string]any{"name": "Delta", "partbookCompanyId": "c2"}).expect(503, "upstream_unavailable")
	w.do(t, call{token: buyer, method: "GET", path: "/api/v1/partbook/suppliers"}).expect(503, "upstream_unavailable")
	w.partbook.Err = partbook.ErrTimeout
	w.do(t, call{token: buyer, method: "GET", path: "/api/v1/partbook/suppliers"}).expect(504, "upstream_timeout")
	w.partbook.Err = nil

	// Sync: a rename follows partbook; a clashing name is skipped without failing the run.
	w.partbook.Companies[3].Name = "Delta Inc"
	w.partbook.Companies[0].Name = "Beta Supply"
	w.do(t, call{token: buyer, method: "POST", path: vendors + "/sync-partbook"}).expect(202)
	sync := func() map[string]map[string]any {
		if err := w.app.Vendors.SyncPartbook(context.Background()); err != nil {
			t.Fatal(err)
		}
		out := map[string]map[string]any{}
		for _, v := range w.do(t, call{token: buyer, method: "GET", path: vendors + "?includeInactive=true"}).expect(200).Items() {
			out[v.(map[string]any)["id"].(string)] = v.(map[string]any)
		}
		return out
	}
	got := sync()
	if v := got[kept.String("id")]; v["name"] != "Delta Inc" || v["active"] != true {
		t.Errorf("synced rename: %v", v)
	}
	if v := got[imp.String("id")]; v["name"] != "Acme Parts" {
		t.Errorf("clashing rename must be skipped: %v", v)
	}

	// A company that is no longer a supplier, or was deleted, deactivates the vendor and keeps the link.
	w.partbook.Companies[0].Name = "Acme Parts"
	w.partbook.Companies[3].IsSupplier = false
	got = sync()
	if v := got[kept.String("id")]; v["active"] != false || v["partbookCompanyId"] != "c4" {
		t.Errorf("not-a-supplier vendor: %v", v)
	}
	w.partbook.Companies = w.partbook.Companies[:3]
	w.partbook.Companies[0].IsSupplier = true
	w.partbook.Companies = append(w.partbook.Companies[:0:0], w.partbook.Companies[1], w.partbook.Companies[2]) // c1 deleted
	got = sync()
	if v := got[imp.String("id")]; v["active"] != false || v["partbookCompanyId"] != "c1" {
		t.Errorf("deleted-company vendor: %v", v)
	}

	// Unlinking (no partbookCompanyId) frees the company and makes name and website editable again.
	v := got[imp.String("id")]
	unlinked := w.do(t, call{token: buyer, method: "PUT", path: w.path("/vendors/{}", imp.String("id")),
		ifMatch: `"` + strconv.Itoa(int(v["version"].(float64))) + `"`, body: map[string]any{"name": "Acme Local", "active": true}}).expect(200)
	if unlinked.String("name") != "Acme Local" || unlinked.JSON()["partbookCompanyId"] != nil {
		t.Errorf("unlinked vendor: %s", unlinked.Body)
	}
	w.partbook.Companies = append(w.partbook.Companies, partbook.Company{ID: "c1", Name: "Acme Parts", IsSupplier: true})
	w.do(t, call{token: buyer, method: "POST", path: vendors + "/import-from-partbook", body: map[string]any{"partbookCompanyId": "c1"}}).expect(201)

	off := setup(t)
	off.do(t, call{token: off.root, method: "GET", path: "/api/v1/partbook/suppliers"}).expect(503, "partbook_disabled")
	off.do(t, call{token: off.root, method: "POST", path: vendors + "/sync-partbook"}).expect(503, "partbook_disabled")
	off.do(t, call{token: off.root, method: "POST", path: vendors + "/import-from-partbook", body: map[string]any{"partbookCompanyId": "c1"}}).expect(503, "partbook_disabled")
}

func TestHTTPPartbookMirror(t *testing.T) {
	w := setupWith(t, map[string]string{
		"PARTBOOK_URL": "https://partbook.example.org", "PARTBOOK_CLIENT_ID": "hub", "PARTBOOK_CLIENT_SECRET": "s",
	})
	buyer := w.userWithRoles(t, "buyer", false, []string{"purchaser"})
	const vendors = "/api/v1/vendors"
	w.partbook.PageSize = 1 // the sync must follow the cursor
	w.partbook.Companies = []partbook.Company{
		{ID: "m1", Name: "Mirror One", Website: "https://one.example.org", IsSupplier: true, Aliases: []string{"M1"}, DefaultCurrency: "TWD"},
		{ID: "m2", Name: "lc", IsSupplier: true},
	}
	local := w.do(t, call{token: buyer, method: "POST", path: vendors, body: map[string]any{"name": "Local Co", "aliases": []string{"LC"}}}).expect(201)

	// nameConflict is set only for an unlinked company whose name a vendor uses.
	page := w.do(t, call{token: buyer, method: "GET", path: "/api/v1/partbook/suppliers"}).expect(200)
	if it := page.Items()[0].(map[string]any); it["nameConflict"] != nil {
		t.Errorf("m1 must have no conflict: %v", it)
	}
	page = w.do(t, call{token: buyer, method: "GET", path: "/api/v1/partbook/suppliers?cursor=" + page.String("nextCursor")}).expect(200)
	nc, _ := page.Items()[0].(map[string]any)["nameConflict"].(map[string]any)
	if nc["vendorId"] != local.String("id") || nc["vendorName"] != "Local Co" {
		t.Errorf("m2 conflict: %s", page.Body)
	}

	byCompany := func() map[string]map[string]any {
		if err := w.app.Vendors.SyncPartbook(context.Background()); err != nil {
			t.Fatal(err)
		}
		out := map[string]map[string]any{}
		for _, v := range w.do(t, call{token: buyer, method: "GET", path: vendors + "?includeInactive=true"}).expect(200).Items() {
			m := v.(map[string]any)
			if id, ok := m["partbookCompanyId"].(string); ok {
				out[id] = m
			}
		}
		return out
	}
	setActive := func(v map[string]any, active bool) map[string]any {
		return w.do(t, call{token: buyer, method: "PUT", path: w.path("/vendors/{}", v["id"].(string)), ifMatch: `"` + strconv.Itoa(int(v["version"].(float64))) + `"`,
			body: map[string]any{"name": v["name"], "active": active, "partbookCompanyId": v["partbookCompanyId"]}}).expect(200).JSON()
	}

	// Auto-create; a clashing name is skipped and the local vendor stays unlinked.
	got := byCompany()
	if v := got["m1"]; v == nil || v["active"] != true || v["name"] != "Mirror One" || v["website"] != "https://one.example.org" {
		t.Errorf("auto-created vendor: %v", v)
	}
	if got["m2"] != nil {
		t.Errorf("m2 must not be created or linked: %v", got["m2"])
	}
	if v := got["m1"]; fmt.Sprint(v["aliases"]) != "[M1]" || v["defaultCurrency"] != "TWD" {
		t.Errorf("aliases and currency must come from partbook: %v", v)
	}

	// A change in partbook reaches the vendor; a hand edit of the two fields is ignored while linked.
	w.partbook.Companies[0].Aliases, w.partbook.Companies[0].DefaultCurrency = []string{"M1", "One"}, ""
	w.do(t, call{token: buyer, method: "PUT", path: w.path("/vendors/{}", got["m1"]["id"].(string)), ifMatch: `"` + strconv.Itoa(int(got["m1"]["version"].(float64))) + `"`,
		body: map[string]any{"name": "x", "aliases": []string{"mine"}, "defaultCurrency": "TWD", "active": true, "partbookCompanyId": "m1"}}).expect(200)
	if v := byCompany()["m1"]; fmt.Sprint(v["aliases"]) != "[M1 One]" || v["defaultCurrency"] != "USD" {
		t.Errorf("sync must apply aliases and fall back to the base currency when partbook has none: %v", v)
	}

	// Missing company: deactivated by the sync; back in the list: reactivated.
	m1 := w.partbook.Companies[0]
	w.partbook.Companies = w.partbook.Companies[1:]
	if v := byCompany()["m1"]; v["active"] != false {
		t.Errorf("missing company must deactivate: %v", v)
	}
	w.partbook.Companies = append(w.partbook.Companies, m1)
	got = byCompany()
	if v := got["m1"]; v["active"] != true {
		t.Errorf("sync-deactivated vendor must be reactivated: %v", v)
	}

	// A vendor a person deactivated is never reactivated, also after a sync deactivation was undone by hand.
	setActive(got["m1"], false)
	got = byCompany()
	if got["m1"]["active"] != false {
		t.Errorf("manually deactivated vendor must stay inactive: %v", got["m1"])
	}
	setActive(got["m1"], true)
	w.partbook.Companies = w.partbook.Companies[:1]
	got = byCompany() // m1 missing: the sync deactivates it and sets the marker
	if got["m1"]["active"] != false {
		t.Fatalf("expected sync deactivation: %v", got["m1"])
	}
	setActive(setActive(got["m1"], true), false) // a person changes active; the marker must go
	w.partbook.Companies = append(w.partbook.Companies, m1)
	if v := byCompany()["m1"]; v["active"] != false {
		t.Errorf("a manual change must clear the sync marker: %v", v)
	}

	// An upstream failure aborts the run.
	w.partbook.Err = partbook.ErrUpstream
	if err := w.app.Vendors.SyncPartbook(context.Background()); err == nil {
		t.Error("sync must fail when partbook fails")
	}
}

func TestHTTPPartbookNameConflicts(t *testing.T) {
	w := setupWith(t, map[string]string{
		"PARTBOOK_URL": "https://partbook.example.org", "PARTBOOK_CLIENT_ID": "hub", "PARTBOOK_CLIENT_SECRET": "s",
	})
	buyer := w.userWithRoles(t, "buyer", false, []string{"purchaser"})
	const vendors = "/api/v1/vendors"
	w.partbook.PageSize = 1 // the endpoint must read every page
	w.partbook.Companies = []partbook.Company{
		{ID: "z1", Name: "Zeta", Website: "https://zeta.example.org", IsSupplier: true},
		{ID: "a1", Name: "alpha", IsSupplier: true},
		{ID: "l1", Name: "Linked Co", IsSupplier: true},
		{ID: "n1", Name: "No Clash", IsSupplier: true},
		{ID: "b1", Name: "Beta Corp", Aliases: []string{"Beta"}, IsSupplier: true}, // clashes by its alias only
	}
	w.do(t, call{token: buyer, method: "POST", path: vendors, body: map[string]any{"name": "Zeta"}}).expect(201)
	alpha := w.do(t, call{token: buyer, method: "POST", path: vendors, body: map[string]any{"name": "Alpha Ltd", "aliases": []string{"ALPHA"}}}).expect(201)
	beta := w.do(t, call{token: buyer, method: "POST", path: vendors, body: map[string]any{"name": "beta"}}).expect(201)
	w.do(t, call{token: buyer, method: "POST", path: vendors + "/import-from-partbook", body: map[string]any{"partbookCompanyId": "l1"}}).expect(201)

	w.do(t, call{token: w.mem, method: "GET", path: "/api/v1/partbook/name-conflicts"}).expect(403, "forbidden")
	got := w.do(t, call{token: buyer, method: "GET", path: "/api/v1/partbook/name-conflicts"}).expect(200).Items()
	if len(got) != 3 {
		t.Fatalf("want 3 conflicts (linked and non-clashing excluded): %v", got)
	}
	first, second, third := got[0].(map[string]any), got[1].(map[string]any), got[2].(map[string]any)
	if first["id"] != "a1" || first["vendorId"] != alpha.String("id") || first["vendorName"] != "Alpha Ltd" ||
		second["id"] != "b1" || second["vendorId"] != beta.String("id") ||
		third["id"] != "z1" || third["website"] != "https://zeta.example.org" {
		t.Errorf("conflicts (sorted by name): %v", got)
	}
	w.partbook.Err = partbook.ErrUpstream
	w.do(t, call{token: buyer, method: "GET", path: "/api/v1/partbook/name-conflicts"}).expect(503, "upstream_unavailable")
	w.partbook.Err = nil

	off := setup(t)
	off.do(t, call{token: off.root, method: "GET", path: "/api/v1/partbook/name-conflicts"}).expect(503, "partbook_disabled")
}

// A sync requested while one is running does not touch the running job and leads to exactly one more run (#120).
func TestHTTPPartbookSyncDuringRun(t *testing.T) {
	w := setupWith(t, map[string]string{
		"PARTBOOK_URL": "https://partbook.example.org", "PARTBOOK_CLIENT_ID": "hub", "PARTBOOK_CLIENT_SECRET": "s",
	})
	ctx := context.Background()
	buyer := w.userWithRoles(t, "buyer", false, []string{"purchaser"})
	request := func() {
		t.Helper()
		w.do(t, call{token: buyer, method: "POST", path: "/api/v1/vendors/sync-partbook"}).expect(202)
	}
	const owner = "replica-a"
	claim := func() *store.Job {
		t.Helper()
		j, err := w.st.ClaimDueJob(ctx, owner, time.Now().UTC(), time.Minute)
		if err != nil {
			t.Fatalf("no sync is due: %v", err)
		}
		return j
	}
	nothingDue := func() {
		t.Helper()
		if j, err := w.st.ClaimDueJob(ctx, "replica-b", time.Now().UTC(), time.Minute); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("a sync is due: %+v, %v", j, err)
		}
	}
	// finish ends a run as the job runner does.
	finish := func(j *store.Job, interval time.Duration) {
		t.Helper()
		if err := w.app.Vendors.RunSyncJob(ctx, j, interval); err != nil {
			t.Fatal(err)
		}
		if err := w.st.CompleteJob(ctx, j.ID, owner); err != nil {
			t.Fatal(err)
		}
	}

	for _, interval := range []time.Duration{0, 6 * time.Hour} {
		request() // the job is absent (first round), then pending for later
		j := claim()
		request()
		request()
		nothingDue()
		if ok, err := w.st.RenewLease(ctx, j.ID, owner, time.Now().UTC().Add(time.Minute)); err != nil || !ok {
			t.Fatalf("interval %v: the running sync lost its lease: %v", interval, err)
		}
		finish(j, interval)
		finish(claim(), interval)
		nothingDue()
	}
	// The periodic run is scheduled for later; a request moves it to now.
	request()
	j := claim()

	// A failed run with a request during it is retried without the backoff, once.
	request()
	if err := w.st.ReleaseJob(ctx, j.ID, owner, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	j = claim()
	if j.Attempts != 2 {
		t.Errorf("attempts = %d, want 2", j.Attempts)
	}
	if err := w.st.ReleaseJob(ctx, j.ID, owner, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	nothingDue()
}
