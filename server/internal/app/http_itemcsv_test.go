package app

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"mime/multipart"
	"strings"
	"testing"
)

// upload is a multipart call with one CSV file.
func upload(t *testing.T, token, path, content string) call {
	t.Helper()
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	p, err := mw.CreateFormFile("file", "items.csv")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = p.Write([]byte(content))
	_ = mw.Close()
	return call{token: token, method: "POST", path: path, rawBody: b.Bytes(), contentType: mw.FormDataContentType()}
}

// csvRows parses a CSV response into maps by column.
func (r *result) csvRows(t *testing.T) []map[string]string {
	t.Helper()
	recs, err := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(r.Body, []byte("\ufeff")))).ReadAll()
	if err != nil || len(recs) == 0 {
		t.Fatalf("not CSV (%v): %s", err, r.Body)
	}
	out := []map[string]string{}
	for _, rec := range recs[1:] {
		m := map[string]string{}
		for i, h := range recs[0] {
			m[h] = rec[i]
		}
		out = append(out, m)
	}
	return out
}

// Items are imported all or nothing, vendors link by alias, and the export carries them back (#42).
func TestHTTPItemCSV(t *testing.T) {
	w := setup(t)
	buyer := w.userWithRoles(t, "buyer", false, []string{"purchaser"})
	vendor := w.do(t, call{token: buyer, method: "POST", path: "/api/v1/vendors", body: map[string]any{"name": "West Coast", "aliases": []string{"wcp"}, "defaultCurrency": "USD"}}).expect(201)
	id, _ := w.openBatch(t, "Round 1")
	items := w.path("/batches/{}/items", id)
	count := func() int { return len(w.do(t, call{token: w.mem, method: "GET", path: items}).expect(200).Items()) }

	tpl := w.do(t, call{token: w.mem, method: "GET", path: items + "/import-template"}).expect(200)
	if !strings.HasPrefix(string(tpl.Body), "\ufeffsubgroup,name,vendor,") || !strings.HasPrefix(tpl.Header.Get("Content-Disposition"), "attachment;") {
		t.Fatalf("template: %q %v", tpl.Body, tpl.Header)
	}

	const header = "name,vendor,quantity,unit_price,currency,priority,purpose,needed_by\n"
	good := header
	for i := range 20 {
		good += fmt.Sprintf("part %d,WCP,2,1.5,usd,P4,drive,2027-01-31\n", i)
	}
	// One bad row: nothing is created, and every problem is named.
	bad := w.do(t, upload(t, w.mem, items+"/import", good+"\n,WCP,x,\"1,5\",USD,9,drive,soon\n")).expect(422, "import_invalid")
	got := map[string]string{}
	for _, e := range bad.JSON()["error"].(map[string]any)["details"].(map[string]any)["errors"].([]any) {
		m := e.(map[string]any)
		if m["row"] != float64(23) {
			t.Errorf("row = %v, want 23", m)
		}
		got[m["column"].(string)] = m["code"].(string)
	}
	want := map[string]string{"name": "required", "quantity": "invalid", "unit_price": "invalid", "priority": "out_of_range", "needed_by": "invalid"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("errors = %v, want %v", got, want)
	}
	w.do(t, upload(t, w.mem, items+"/import", "name,colour\nx,red\n")).expect(422, "import_invalid")
	w.do(t, upload(t, w.mem, items+"/import", header+strings.Repeat("a,,1,1,USD,3,x,\n", 1001))).expect(413, "payload_too_large")
	w.do(t, upload(t, w.mem, items+"/import", strings.Repeat("x", 5<<20+1))).expect(413, "payload_too_large")
	if n := count(); n != 0 {
		t.Fatalf("%d items after failed imports", n)
	}

	// A file above the 1 MB limit of JSON bodies is accepted.
	big := header + "motor,Unknown shop,1,3,USD,,drive,\n" + strings.Repeat(strings.Repeat(" ", 1000)+"\n", 1100)
	dry := w.do(t, upload(t, w.mem, items+"/import?dryRun=true", big)).expect(200).JSON()
	if vs := dry["unmatchedVendors"].([]any); dry["rows"] != float64(1) || dry["created"] != float64(0) || len(vs) != 1 || vs[0] != "Unknown shop" || count() != 0 {
		t.Errorf("dry run = %v", dry)
	}
	if res := w.do(t, upload(t, w.mem, items+"/import", good)).expect(201).JSON(); res["created"] != float64(20) || len(res["unmatchedVendors"].([]any)) != 0 {
		t.Errorf("import = %v", res)
	}
	list := w.do(t, call{token: w.mem, method: "GET", path: items}).expect(200).Items()
	seen := map[any]bool{}
	for _, it := range list {
		m := it.(map[string]any)
		seen[m["seqNo"]] = true
		if m["vendorId"] != vendor.String("id") || m["priority"] != float64(4) || m["neededBy"] != "2027-01-31" || m["status"] != "pending" {
			t.Fatalf("imported item = %v", m)
		}
	}
	if len(list) != 20 || len(seen) != 20 {
		t.Errorf("%d items with %d numbers", len(list), len(seen))
	}

	// Only whoever may add items imports; the export is for everyone who reads the batch.
	w.do(t, upload(t, buyer, items+"/import", good)).expect(403, "forbidden")
	formula := itemBody("=SUM(A1)")
	formula["productUrl"] = ""
	w.do(t, call{token: w.mem, method: "POST", path: items, body: formula}).expect(201)
	rows := w.do(t, call{token: w.mem, method: "GET", path: items + "/export"}).expect(200).csvRows(t)
	if len(rows) != 21 {
		t.Fatalf("exported %d rows", len(rows))
	}
	byName := map[string]map[string]string{}
	for _, r := range rows {
		byName[r["name"]] = r
	}
	if r := byName["part 0"]; r["vendor"] != "West Coast" || r["unit_price"] != "1.50" || r["estimated_amount"] != "3.00" || r["requester"] != "Mem" || r["needed_by"] != "2027-01-31" || r["actual_cost"] != "" {
		t.Errorf("exported row = %v", r)
	}
	if byName["'=SUM(A1)"] == nil {
		t.Errorf("the formula is not guarded: %v", byName)
	}
}
