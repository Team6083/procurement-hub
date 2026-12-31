package domain

import "testing"

func TestFulfillmentFinished(t *testing.T) {
	for f, want := range map[Fulfillment]bool{
		FulfillReceived: true, FulfillClosed: true, FulfillUnpurchasable: true, FulfillExternal: true,
		FulfillNotOrdered: false, FulfillPartiallyOrdered: false, FulfillOrdered: false, FulfillPartiallyReceived: false,
	} {
		if f.Finished() != want {
			t.Errorf("%s.Finished() = %v", f, !want)
		}
	}
}
