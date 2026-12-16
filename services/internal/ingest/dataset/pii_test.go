package dataset

import (
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestDetectPIIColumnsByName(t *testing.T) {
	tests := []struct {
		name string
		pii  bool
	}{
		{"email", true},
		{"contact_phone", true},
		{"first_name", true},
		{"home_address", true},
		{"zip", true},
		{"postcode", true},
		{"customer_id", true},
		{"user_ref", true},
		{"account_no", true},
		{"date_of_birth", true},
		{"client_ip", true},
		{"invoice", false},
		{"description", false},
		{"username", false},
		{"stock_code", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hits := DetectPIIColumns([]ColumnProfile{col(tt.name, "string", 10, 0, 10)}, Sample{})
			if (len(hits) == 1) != tt.pii {
				t.Fatalf("hits = %+v, want pii %v", hits, tt.pii)
			}
		})
	}
}

func TestDetectPIIColumnsByValue(t *testing.T) {
	tests := []struct {
		value, kind, want string
	}{
		{"a.b@example.org", "string", "email"},
		{"+44 20 7946 0958", "string", "phone"},
		{"(555) 123-4567", "string", "phone"},
		{"4111 1111 1111 1111", "string", "card"},
		{"4111111111111111", "bigint", "card"},
		{"192.168.10.4", "string", "ipv4"},
		{"4111111111111112", "bigint", ""},
		{"1234567.89", "double", ""},
		{"999.1.1.1", "string", ""},
		{"12345678", "string", ""},
		{"ZINC LACE BOX", "string", ""},
		{"C489435", "string", ""},
		{"2010-12-01 08:12:00", "string", ""},
	}
	for _, tt := range tests {
		t.Run(tt.value, func(t *testing.T) {
			s := Sample{Columns: []string{"other", "notes"}, Rows: [][]string{{"x", "plain"}, {"y", tt.value}, {"z"}}}
			hits := DetectPIIColumns([]ColumnProfile{col("notes", tt.kind, 10, 0, 10)}, s)
			got := ""
			if len(hits) == 1 {
				got = hits[0].Reason
			}
			if got != tt.want {
				t.Fatalf("reason = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestDetectPIIColumnsReadsTopValues(t *testing.T) {
	c := col("contact", "string", 10, 0, 2)
	c.TopValues = []TopValue{{Value: "team", Count: 5}, {Value: "x@y.io", Count: 1}}
	got := DetectPIIColumns([]ColumnProfile{c, col("description", "string", 10, 0, 3)}, Sample{})
	if diff := cmp.Diff([]PIIHit{{Column: "contact", Reason: "email"}}, got); diff != "" {
		t.Fatalf("hits (-want +got):\n%s", diff)
	}
}

func TestDetectPIIColumnsOnRetail(t *testing.T) {
	got := DetectPIIColumns(retailProfile(), Sample{})
	if diff := cmp.Diff([]PIIHit{{Column: "customer_id", Reason: "name"}}, got); diff != "" {
		t.Fatalf("hits (-want +got):\n%s", diff)
	}
}
