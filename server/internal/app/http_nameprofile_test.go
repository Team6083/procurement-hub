package app

import (
	"net/url"
	"reflect"
	"testing"
	"time"
)

// Every person in a response carries the name claims of their newest token, whichever client it was issued to (#187).
func TestHTTPNameProfile(t *testing.T) {
	w := setup(t)
	buyer := w.userWithRoles(t, "buyer", false, []string{"purchaser"})
	now := time.Now()
	signIn := func(name string, age time.Duration, extra map[string]any) map[string]any {
		t.Helper()
		claims := map[string]any{"sub": "sub-" + name, "preferred_username": name, "email": name + "@example.org", "iat": now.Add(age).Unix()}
		for k, v := range extra {
			claims[k] = v
		}
		return w.do(t, call{token: w.idp.token(t, claims), method: "GET", path: "/api/v1/me"}).expect(200).JSON()
	}
	want := func(where string, person any, profile map[string]any) {
		t.Helper()
		if got := person.(map[string]any)["profile"]; !reflect.DeepEqual(got, profile) {
			t.Errorf("%s: profile = %v, want %v", where, got, profile)
		}
	}

	// An unknown preference value is left out; a client that syncs no memberships still updates the name.
	appr := map[string]any{"name": "小明 王", "given_name": "小明", "family_name": "王", "nickname": "Ming", "name_preference": "nickname"}
	claims := map[string]any{"azp": "another-spa", "name_order_preference": "sideways"}
	for k, v := range appr {
		claims[k] = v
	}
	want("me", signIn("appr", time.Minute, claims), appr)
	// Neither an older token nor one without name claims changes it.
	for where, m := range map[string]map[string]any{
		"older token":       signIn("appr", 30*time.Second, map[string]any{"name": "Old"}),
		"no name claims":    signIn("appr", 2*time.Minute, nil),
		"only a preference": signIn("appr", 3*time.Minute, map[string]any{"name_preference": "full_name"}),
	} {
		want(where, m, appr)
		if m["displayName"] != appr["name"] {
			t.Errorf("%s: displayName = %v", where, m["displayName"])
		}
	}

	id, items := w.confirmedBatch(t, "Round 1", "motor")
	want("approver", w.item(t, id, items[0])["approver"], appr)
	found := false
	for _, m := range w.do(t, call{token: w.adm, method: "GET", path: w.path("/teams/{}", w.teamID) + "/members"}).expect(200).Items() {
		if m.(map[string]any)["userId"] == w.apprID {
			want("member", m, appr)
			found = true
		}
	}
	if !found {
		t.Error("approver not in the member list")
	}
	// Found by the nickname and by the full name as shown, family name first.
	for _, q := range []string{"ming", "王小明"} {
		us := w.do(t, call{token: w.adm, method: "GET", path: "/api/v1/users?q=" + url.QueryEscape(q)}).expect(200).Items()
		if len(us) != 1 {
			t.Fatalf("search %q: %v", q, us)
		}
		want("search "+q, us[0], appr)
	}

	vendor := w.do(t, call{token: buyer, method: "POST", path: "/api/v1/vendors", body: map[string]any{"name": "WCP", "aliases": []string{}, "defaultCurrency": "USD"}}).expect(201)
	order := w.do(t, call{token: buyer, method: "POST", path: "/api/v1/vendor-orders", body: map[string]any{"vendorId": vendor.String("id")}}).expect(201)
	want("owner", order.JSON()["owners"].([]any)[0], map[string]any{"name": "Buyer"})
	order = w.do(t, call{token: buyer, method: "POST", path: w.path("/vendor-orders/{}", order.String("id")) + "/lines", ifMatch: order.ETag(),
		body: map[string]any{"itemId": items[0], "unitPrice": "1"}}).expect(201)
	want("requester", order.JSON()["lines"].([]any)[0].(map[string]any)["requester"], map[string]any{"name": "Mem"})
}
