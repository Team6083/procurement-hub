package app

import (
	"testing"
	"time"

	"github.com/shopspring/decimal"
)

// Three teams share an order with shipping, a coupon for one team and a fee paid separately in another
// currency: the teams' reports add up exactly to what was paid (#43).
func TestHTTPCostReport(t *testing.T) {
	w := setup(t)
	buyer := w.userWithRoles(t, "buyer", false, []string{"purchaser"})
	vendor := w.do(t, call{token: buyer, method: "POST", path: "/api/v1/vendors", body: map[string]any{"name": "WCP", "aliases": []string{}, "defaultCurrency": "TWD"}}).expect(201)
	teams := []string{w.teamID}
	for _, slug := range []string{"beta", "gamma"} {
		teams = append(teams, w.do(t, call{token: w.root, method: "POST", path: "/api/v1/teams", body: map[string]any{"slug": slug, "name": slug, "firstAdminUserId": w.admID}}).expect(201).String("id"))
	}
	newOrder := func(price any, teams ...string) (string, *result) {
		o := w.do(t, call{token: buyer, method: "POST", path: "/api/v1/vendor-orders", body: map[string]any{"vendorId": vendor.String("id")}}).expect(201)
		op := w.path("/vendor-orders/{}", o.String("id"))
		for _, team := range teams {
			o = w.do(t, call{token: buyer, method: "POST", path: op + "/lines", ifMatch: o.ETag(), body: map[string]any{"teamId": team, "name": "part", "quantity": 1, "unitPrice": price}}).expect(201)
		}
		return op, o
	}
	op, o := newOrder("100", teams...)
	for _, body := range []map[string]any{
		costBody("shipping", "with_checkout", "TWD", "50", "", nil),
		costBody("discount", "with_checkout", "TWD", "-20", "coupon", map[string]any{"allocation": map[string]any{"mode": "teams", "teamIds": []string{teams[1]}}}),
		costBody("tax", "separate", "JPY", "500", "customs", map[string]any{"actualAmountBase": "7.77"}),
	} {
		o = w.do(t, call{token: buyer, method: "POST", path: op + "/cost-entries", ifMatch: o.ETag(), body: body}).expect(201)
	}
	o = w.do(t, call{token: buyer, method: "PUT", path: op, ifMatch: o.ETag(), body: map[string]any{
		"vendorId": vendor.String("id"), "currency": "TWD", "ownerIds": []string{}, "chargedAmountBase": "10.01"}}).expect(200)
	w.do(t, call{token: buyer, method: "POST", path: op + "/place", ifMatch: o.ETag()}).expect(200)
	newOrder("999", w.teamID) // a draft is not a cost

	report := func(token, query string) *result {
		return w.do(t, call{token: token, method: "GET", path: "/api/v1/reports/costs?" + query})
	}
	sum := decimal.Zero
	for _, team := range teams {
		r := report(buyer, "teamId="+team).expect(200)
		if n := len(r.Items()); n != 1 {
			t.Fatalf("team %s has %d rows: %s", team, n, r.Body)
		}
		sum = sum.Add(decimal.RequireFromString(r.String("totalBase")))
	}
	if all := report(buyer, "").expect(200); sum.String() != "17.78" || all.String("totalBase") != "17.78" || all.JSON()["incompleteRows"] != float64(0) || len(all.Items()) != 3 {
		t.Errorf("teams add up to %s; all: %s", sum, all.Body)
	}

	// The placed date bounds the report.
	today := time.Now().UTC()
	day := func(d int) string { return today.AddDate(0, 0, d).Format(time.DateOnly) }
	if n := len(report(buyer, "from="+day(-1)+"&to="+day(1)).expect(200).Items()); n != 3 {
		t.Errorf("around today: %d rows", n)
	}
	if n := len(report(buyer, "from="+day(2)).expect(200).Items()); n != 0 {
		t.Errorf("from the day after tomorrow: %d rows", n)
	}
	if n := len(report(buyer, "to="+day(-2)).expect(200).Items()); n != 0 {
		t.Errorf("until the day before yesterday: %d rows", n)
	}

	// Members query only their own team.
	report(w.mem, "teamId="+w.teamID).expect(200)
	report(w.mem, "").expect(400, "invalid_request")
	report(w.mem, "teamId="+teams[1]).expect(403, "forbidden")

	// Without a conversion the amounts are empty and the notes say why.
	op, o = newOrder("5", w.teamID)
	w.do(t, call{token: buyer, method: "POST", path: op + "/place", ifMatch: o.ETag()}).expect(200)
	rows := report(w.mem, "format=csv&teamId="+w.teamID).expect(200).csvRows(t)
	if len(rows) != 2 {
		t.Fatalf("csv rows = %v", rows)
	}
	if r := rows[0]; r["vendor"] != "WCP" || r["unit_price"] != "100.00" || r["units_per_pack"] != "1" || r["cost_currency"] != "USD" || r["total_cost"] == "" || r["notes"] != "" || r["provisional"] != "no" {
		t.Errorf("complete row = %v", r)
	}
	if r := rows[1]; r["unit_price"] != "5.00" || r["total_cost"] != "" || r["notes"] != "no_conversion" {
		t.Errorf("incomplete row = %v", r)
	}
}
