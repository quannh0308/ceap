package dataset

import (
	"testing"

	"github.com/google/go-cmp/cmp"
)

func col(name, kind string, rows, nulls, distinct int64) ColumnProfile {
	return ColumnProfile{Name: name, Type: kind, RowCount: rows, NullCount: nulls, NonNullCount: rows - nulls, DistinctCount: distinct}
}

func retailProfile() []ColumnProfile {
	return []ColumnProfile{
		col("invoice", "string", 3000, 0, 439),
		col("stock_code", "string", 3000, 0, 400),
		col("description", "string", 3000, 60, 401),
		col("quantity", "bigint", 3000, 0, 7),
		col("invoice_date", "timestamp", 3000, 0, 439),
		col("price", "double", 3000, 0, 344),
		col("customer_id", "double", 3000, 578, 341),
		col("country", "string", 3000, 0, 6),
	}
}

func olistProfile() []ColumnProfile {
	return []ColumnProfile{
		col("order_id", "string", 2000, 0, 2000),
		col("customer_id", "string", 2000, 0, 2000),
		col("order_status", "string", 2000, 0, 3),
		col("order_purchase_timestamp", "timestamp", 2000, 0, 2000),
		col("order_delivered_customer_date", "timestamp", 2000, 209, 1792),
		col("review_score", "bigint", 2000, 751, 6),
	}
}

func paysimProfile() []ColumnProfile {
	return []ColumnProfile{
		col("step", "bigint", 5000, 0, 743),
		col("type", "string", 5000, 0, 5),
		col("amount", "double", 5000, 0, 4997),
		col("name_orig", "string", 5000, 0, 5000),
		col("name_dest", "string", 5000, 0, 5000),
		col("is_fraud", "bigint", 5000, 0, 2),
	}
}

func candidateNames(cands []Candidate) []string {
	var names []string
	for _, c := range cands {
		names = append(names, c.Column)
	}
	return names
}

func TestDetectKeyCandidates(t *testing.T) {
	tests := []struct {
		name string
		cols []ColumnProfile
		pii  []string
		want []string
	}{
		{"retail", retailProfile(), []string{"customer_id"}, []string{"stock_code", "invoice", "quantity", "country"}},
		{"olist", olistProfile(), []string{"customer_id"}, []string{"order_id", "customer_id", "order_status"}},
		{"paysim", paysimProfile(), []string{"name_orig", "name_dest"}, []string{"step", "type", "name_orig", "name_dest"}},
		{"no candidate", []ColumnProfile{col("price", "double", 10, 0, 10), col("flag", "boolean", 10, 0, 2)}, nil, nil},
		{"empty table", []ColumnProfile{col("code", "string", 0, 0, 0)}, nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := candidateNames(DetectKeyCandidates(tt.cols, tt.pii))
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Fatalf("key candidates (-want +got):\n%s", diff)
			}
		})
	}
}

func TestDetectKeyCandidatesFlagsNamedAndPII(t *testing.T) {
	got := DetectKeyCandidates(olistProfile(), []string{"customer_id"})
	if !got[0].Named || got[0].PII || !got[1].PII || got[2].Named {
		t.Fatalf("flags = %+v", got)
	}
	if got[0].DistinctRatio != 1 {
		t.Fatalf("ratio = %v", got[0].DistinctRatio)
	}
}

func TestDetectTimeCandidates(t *testing.T) {
	tests := []struct {
		name string
		cols []ColumnProfile
		want []string
	}{
		{"retail", retailProfile(), []string{"invoice_date"}},
		{"olist skips the column with 10% nulls", olistProfile(), []string{"order_purchase_timestamp"}},
		{"paysim has no time column", paysimProfile(), nil},
		{"date type", []ColumnProfile{col("day", "date", 10, 0, 10)}, []string{"day"}},
		{"timestamp without zone", []ColumnProfile{col("tpep_pickup_datetime", "timestamp_ntz", 10, 0, 10)}, []string{"tpep_pickup_datetime"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if diff := cmp.Diff(tt.want, candidateNames(DetectTimeCandidates(tt.cols))); diff != "" {
				t.Fatalf("time candidates (-want +got):\n%s", diff)
			}
		})
	}
}

func TestSuggestKeyPair(t *testing.T) {
	cols := []ColumnProfile{col("price", "double", 10, 0, 4), col("flag", "boolean", 10, 0, 2), col("amount", "double", 10, 0, 9)}
	if diff := cmp.Diff([]string{"amount", "price"}, SuggestKeyPair(cols)); diff != "" {
		t.Fatalf("pair (-want +got):\n%s", diff)
	}
	if got := SuggestKeyPair(cols[:1]); len(got) != 1 {
		t.Fatalf("pair of one column = %v", got)
	}
}
