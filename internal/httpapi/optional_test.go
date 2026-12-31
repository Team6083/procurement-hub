package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestOptionalFieldsDistinguishAbsentNullValue(t *testing.T) {
	type body struct {
		Role optionalRole   `json:"role"`
		When optionalTime   `json:"when"`
		Vis  optionalString `json:"vis"`
	}
	var absent body
	if err := json.Unmarshal([]byte(`{}`), &absent); err != nil {
		t.Fatal(err)
	}
	if absent.Role.Set || absent.When.Set || absent.Vis.Set {
		t.Fatalf("absent fields reported as set: %+v", absent)
	}

	var null body
	if err := json.Unmarshal([]byte(`{"role":null,"when":null,"vis":null}`), &null); err != nil {
		t.Fatal(err)
	}
	if !null.Role.Set || !null.Role.Null || !null.When.Set || null.When.Value != nil || !null.Vis.Set || null.Vis.Value != "" {
		t.Fatalf("explicit null not detected: %+v", null)
	}

	var val body
	if err := json.Unmarshal([]byte(`{"role":"admin","when":"2030-01-02T03:04:05+08:00","vis":"members"}`), &val); err != nil {
		t.Fatal(err)
	}
	if val.Role.Null || val.Role.Role != "admin" || val.When.Value == nil || val.When.Value.Hour() != 19 || val.Vis.Value != "members" {
		t.Fatalf("values wrong: %+v", val)
	}
	if err := json.Unmarshal([]byte(`{"when":"yesterday"}`), &val); err == nil {
		t.Fatal("bad timestamp should fail")
	}
}

func TestIfMatchParsing(t *testing.T) {
	if got, e := ifMatch(newReq(t, `"3"`)); e != nil || got != 3 {
		t.Errorf("strong ETag: got %d,%v", got, e)
	}
	for in, want := range map[string]struct {
		status int
		code   string
	}{
		``:         {428, "if_match_required"},
		`*`:        {428, "if_match_required"},
		`W/"7"`:    {412, "version_conflict"},
		`"abc"`:    {412, "version_conflict"},
		`"0"`:      {412, "version_conflict"},
		`12`:       {400, "invalid_request"},
		`abc`:      {400, "invalid_request"},
		`"1", "2"`: {400, "invalid_request"},
		`"1`:       {400, "invalid_request"},
	} {
		_, e := ifMatch(newReq(t, in))
		if e == nil || e.Status != want.status || e.Code != want.code {
			t.Errorf("%q: got %+v want %d %s", in, e, want.status, want.code)
		}
	}
}

func newReq(t *testing.T, ifm string) *http.Request {
	t.Helper()
	r := httptest.NewRequest("PATCH", "/x", nil)
	if ifm != "" {
		r.Header.Set("If-Match", ifm)
	}
	return r
}
