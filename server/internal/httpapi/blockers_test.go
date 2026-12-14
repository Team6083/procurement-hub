package httpapi

import (
	"encoding/json"
	"testing"

	"github.com/team6083/procurement-hub/server/internal/service"
)

func TestGroupBlockersKeepsParentID(t *testing.T) {
	g := groupBlockers([]service.Blocker{
		{Type: "vendor_order_line", ID: "l1", Label: "Line 1", ParentID: "o1"},
		{Type: "batch", ID: "b1", Label: "Batch"},
	})
	b, _ := json.Marshal(g)
	want := `[{"objectType":"vendor_order_line","count":1,"sample":[{"id":"l1","label":"Line 1","parentId":"o1"}]},{"objectType":"batch","count":1,"sample":[{"id":"b1","label":"Batch"}]}]`
	if string(b) != want {
		t.Errorf("got %s", b)
	}
}
