package app

import (
	"fmt"
	"reflect"
	"testing"
)

// Setting, changing and clearing a default subgroup is audited with the caller
// as actor, by the member themselves and by a team admin; a no-op is not.
func TestHTTPDefaultSubgroupAudit(t *testing.T) {
	w := setup(t)
	team := w.path("/teams/{}", w.teamID)
	ver := w.do(t, call{token: w.adm, method: "GET", path: team}).expect(200).ETag()
	ver = w.do(t, call{token: w.adm, method: "POST", path: team + "/subgroups", ifMatch: ver, body: map[string]any{"name": "Hardware"}}).expect(200).ETag()
	sgs := w.do(t, call{token: w.adm, method: "POST", path: team + "/subgroups", ifMatch: ver, body: map[string]any{"name": "Software"}}).expect(200).JSON()["subgroups"].([]any)
	hw, sw := sgs[0].(map[string]any)["id"].(string), sgs[1].(map[string]any)["id"].(string)

	memberVersion := func(userID string) string {
		for _, it := range w.do(t, call{token: w.adm, method: "GET", path: team + "/members"}).expect(200).Items() {
			if m := it.(map[string]any); m["userId"] == userID {
				return fmt.Sprintf(`"%v"`, m["version"])
			}
		}
		t.Fatalf("member %s not found", userID)
		return ""
	}
	// events returns [actor, from, to] of each default subgroup event for the user, oldest first
	// (the team audit lists the newest first).
	events := func(userID string) [][3]any {
		var out [][3]any
		for _, e := range w.do(t, call{token: w.adm, method: "GET", path: team + "/audit?limit=100"}).expect(200).Items() {
			ev := e.(map[string]any)
			if ev["action"] != "membership.default_subgroup_set" || ev["objectType"] != "membership" || ev["objectId"] != userID {
				continue
			}
			ch := ev["changes"].([]any)
			if len(ch) != 1 || ch[0].(map[string]any)["field"] != "defaultSubgroupId" {
				t.Fatalf("changes = %v", ch)
			}
			out = append([][3]any{{ev["actor"], ch[0].(map[string]any)["from"], ch[0].(map[string]any)["to"]}}, out...)
		}
		return out
	}

	for _, c := range []struct {
		name, token, actorID, userID string
	}{
		{"self", w.mem, w.memID, w.memID},
		{"team admin", w.adm, w.admID, w.apprID},
	} {
		t.Run(c.name, func(t *testing.T) {
			path := team + "/members/" + c.userID
			etag := memberVersion(c.userID)
			patch := func(sg string) {
				t.Helper()
				etag = w.do(t, call{token: c.token, method: "PATCH", path: path, ifMatch: etag, body: map[string]any{"defaultSubgroupId": sg}}).expect(200).ETag()
			}
			patch(hw) // set
			patch(sw) // change
			patch(sw) // no-op
			patch("") // clear
			patch("") // no-op on cleared
			want := [][3]any{{c.actorID, nil, hw}, {c.actorID, hw, sw}, {c.actorID, sw, nil}}
			if got := events(c.userID); !reflect.DeepEqual(got, want) {
				t.Errorf("events = %v, want %v", got, want)
			}
		})
	}

	// A PATCH that changes the manual role and the default subgroup writes one event per field.
	path := team + "/members/" + w.apprID
	w.do(t, call{token: w.adm, method: "PATCH", path: path, ifMatch: memberVersion(w.apprID), body: map[string]any{"manualRole": "admin", "defaultSubgroupId": hw}}).expect(200)
	if got := events(w.apprID); len(got) != 4 || !reflect.DeepEqual(got[3], [3]any{w.admID, nil, hw}) {
		t.Errorf("events after combined PATCH = %v", got)
	}
	roles := 0
	for _, e := range w.do(t, call{token: w.adm, method: "GET", path: team + "/audit?limit=100"}).expect(200).Items() {
		if ev := e.(map[string]any); ev["action"] == "membership.manual_role_set" && ev["objectId"] == w.apprID {
			roles++
		}
	}
	if roles != 2 { // added as member in setup, then promoted
		t.Errorf("manual role events = %d, want 2", roles)
	}
}

// A manual role change records "no role" as null, both when a member is added
// (from none) and when the manual role is removed (to none).
func TestHTTPManualRoleAuditNoValue(t *testing.T) {
	w := setup(t)
	team := w.path("/teams/{}", w.teamID)
	members := w.do(t, call{token: w.adm, method: "GET", path: team + "/members"}).expect(200)
	var etag string
	for _, it := range members.Items() {
		if m := it.(map[string]any); m["userId"] == w.apprID {
			etag = fmt.Sprintf(`"%v"`, m["version"])
		}
	}
	w.do(t, call{token: w.adm, method: "DELETE", path: team + "/members/" + w.apprID, ifMatch: etag}).expect(204)

	// [from, to] of each manual role event, oldest first (the team audit lists the newest first).
	var got [][2]any
	for _, e := range w.do(t, call{token: w.adm, method: "GET", path: team + "/audit?limit=100"}).expect(200).Items() {
		ev := e.(map[string]any)
		if ev["action"] != "membership.manual_role_set" || ev["objectId"] != w.apprID {
			continue
		}
		ch := ev["changes"].([]any)[0].(map[string]any)
		got = append([][2]any{{ch["from"], ch["to"]}}, got...)
	}
	if want := [][2]any{{nil, "member"}, {"member", nil}}; !reflect.DeepEqual(got, want) {
		t.Errorf("manual role events = %v, want %v", got, want)
	}
}
