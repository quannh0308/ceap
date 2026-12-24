package check

import "testing"

func TestOnlyAColumnThatNamesItsRowIsMeantToBeUnique(t *testing.T) {
	cases := []struct {
		column, table, noun string
		want                bool
	}{
		{"pk", "shop_lines", "order line", true},
		{"shipment_id", "parcel_shipments", "parcel", true},
		{"parcel_id", "depot_log", "parcel", true},
		{"sender_account", "wallet_moves", "transfer", false},
		{"pickup_time", "cab_rides", "ride", false},
		{"param_1", "app_logs", "log line", false},
	}
	for _, c := range cases {
		if got := NamesItsRow(c.column, c.table, c.noun); got != c.want {
			t.Errorf("%s of %s: %v, want %v", c.column, c.table, got, c.want)
		}
	}
}
