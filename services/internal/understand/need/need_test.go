package need

import (
	"strings"
	"testing"
	"time"

	"pgregory.net/rapid"
)

var reviewRequest = Unlocker{Name: "review-request", Requires: []Requirement{
	{ID: "customer", What: "customer id", Why: "to know who bought", AnyOf: []string{"customer"}, Column: "customer_id", Type: "string"},
	ActionKinds[0].Requires[0],
}}

var retail = Input{Rows: 1067371, Columns: []Column{{Name: "Invoice"}, {Name: "Description", Empty: 4382}, {Name: "Customer ID", Empty: 243007}}}

func TestFindNeedsOnRetail(t *testing.T) {
	in := retail
	in.Unlocks = append([]Unlocker{reviewRequest}, ActionKinds...)
	got := FindNeeds(in)
	tests := []struct {
		id      string
		rows    int64
		unlocks []string
	}{
		{"measured:Customer ID", 243007, []string{"review-request"}},
		{"template:contact", 1067371, []string{"review-request", "ask"}},
	}
	if len(got) != len(tests) {
		t.Fatalf("got %d needs: %+v", len(got), got)
	}
	for i, tt := range tests {
		if got[i].ID != tt.id || got[i].Rows != tt.rows || strings.Join(got[i].Unlocks, ",") != strings.Join(tt.unlocks, ",") {
			t.Errorf("need %d = %+v, want %+v", i, got[i], tt)
		}
	}
	if !strings.Contains(got[0].What, "243,007 rows (22.8%)") || !got[0].Effect.Measured {
		t.Errorf("coverage need = %+v", got[0])
	}
}

func TestFindNeedsKeepsProposedAndClosesDelivered(t *testing.T) {
	cat := Need{ID: "proposed:category", Source: SourceProposed, What: "product category", Why: "w",
		Suggested: &Suggestion{Column: "category"}, Status: StatusProposed}
	gone := Need{ID: "proposed:reason", Source: SourceProposed, Status: StatusRejected, Suggested: &Suggestion{Column: "reason"}}
	in := retail
	in.Stored = []Need{cat, gone}
	in.Requests = []Request{{NeedID: "template:contact", Status: RequestOpen}}
	got := FindNeeds(in)
	if len(got) != 2 || got[0].ID != "proposed:category" || got[0].Rows != retail.Rows {
		t.Fatalf("got %+v", got)
	}
	if got[1].Status != StatusDelivered || got[1].Request.Status != RequestDelivered {
		t.Errorf("delivered = %+v", got[1])
	}
	in.Columns = append(in.Columns, Column{Name: "Category"})
	if got := FindNeeds(in); got[0].ID == "proposed:category" {
		t.Errorf("a column that arrived still shows as a need: %+v", got)
	}
}

func TestNoNeedForAColumnUnderTheFloor(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		rows := rapid.Int64Range(1, 1e9).Draw(t, "rows")
		empty := rapid.Int64Range(0, rows).Draw(t, "empty")
		in := Input{Rows: rows, Columns: []Column{{Name: "customer_id", Empty: empty}}, Unlocks: []Unlocker{reviewRequest}}
		raised := false
		for _, n := range FindNeeds(in) {
			raised = raised || n.ID == "measured:customer_id"
		}
		if raised != (float64(empty) > EmptyFloor*float64(rows)) {
			t.Fatalf("rows %d empty %d raised %v", rows, empty, raised)
		}
	})
}

func TestReviewNeed(t *testing.T) {
	p := Need{ID: "proposed:x", Source: SourceProposed, Status: StatusProposed}
	tests := []struct {
		n      Need
		action string
		want   string
		bad    bool
	}{
		{p, "accept", StatusOpen, false},
		{p, "reject", StatusRejected, false},
		{p, "edit", "", true},
		{Need{Source: SourceTemplate, Status: StatusOpen}, "accept", "", true},
	}
	for _, tt := range tests {
		got, err := ReviewNeed(tt.n, tt.action)
		if (err != nil) != tt.bad || got.Status != tt.want {
			t.Errorf("ReviewNeed(%v, %s) = %v, %v", tt.n, tt.action, got, err)
		}
	}
}

func TestRequestText(t *testing.T) {
	in := retail
	in.Unlocks = ActionKinds
	n := FindNeeds(in)[0]
	text := BuildRequestText(n, "online_retail_full", "https://example.com/datasets/online_retail_full")
	for _, want := range []string{"No customer email or phone number", "Reach: 1,067,371 rows", "It unlocks: ask", "customer_email (string)", "personal data", "example.com"} {
		if !strings.Contains(text, want) {
			t.Errorf("request text misses %q:\n%s", want, text)
		}
	}
}

func TestRequestTextNeverCarriesAValue(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		value := rapid.StringMatching(`[a-z]{6,12}@[a-z]{4,8}\.com`).Draw(t, "value")
		in := Input{Rows: 10, Columns: []Column{{Name: "customer_id", Empty: 5}}, Unlocks: []Unlocker{reviewRequest}}
		for _, n := range FindNeeds(in) {
			if strings.Contains(BuildRequestText(n, "d", ""), value) {
				t.Fatalf("value %s leaked", value)
			}
		}
	})
}

func TestSetRequest(t *testing.T) {
	now := time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
	open := Need{ID: "template:contact", Status: StatusOpen}
	r, err := SetRequest(open, "", "", "ana", now)
	if err != nil || r.Status != RequestOpen || r.Channel != ChannelCopy || !r.SentAt.Equal(now) {
		t.Fatalf("SetRequest = %+v, %v", r, err)
	}
	open.Request = &r
	r2, err := SetRequest(open, RequestAccepted, "", "bo", now.Add(time.Hour))
	if err != nil || !r2.SentAt.Equal(now) || r2.UpdatedBy != "bo" {
		t.Errorf("update = %+v, %v", r2, err)
	}
	for _, bad := range []struct {
		n      Need
		status string
	}{{open, "delivered"}, {Need{Status: StatusProposed}, ""}} {
		if _, err := SetRequest(bad.n, bad.status, "", "x", now); err == nil {
			t.Errorf("SetRequest(%v, %s) passed", bad.n, bad.status)
		}
	}
	open.Request = &r
	if got := FindStale([]Need{open}, now.Add(31*24*time.Hour), 30*24*time.Hour); len(got) != 1 {
		t.Errorf("stale = %v", got)
	}
}

func TestProposeNeeds(t *testing.T) {
	ps := []Proposal{
		{What: "product category", Why: "group products", Column: "Category", Type: "string"},
		{What: "already there", Why: "w", Column: "Invoice"},
		{What: "", Why: "w", Column: "x"},
		{What: "reason", Why: "w", Column: "cancel_reason", Type: "text"},
	}
	got := ProposeNeeds(ps, retail.Columns, []Need{{ID: "proposed:cancelreason"}})
	if len(got) != 1 || got[0].ID != "proposed:category" || got[0].Suggested.Type != "string" || got[0].Status != StatusProposed {
		t.Errorf("ProposeNeeds = %+v", got)
	}
}

func TestDeliveredNeedShowsTheGain(t *testing.T) {
	now := time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
	in := retail
	in.Unlocks = ActionKinds
	open := FindNeeds(in)[0]
	r, err := SetRequest(open, "", "", "ana", now)
	if err != nil {
		t.Fatal(err)
	}
	got := FindNeeds(Input{Rows: retail.Rows, Requests: []Request{r}})
	if len(got) != 1 || got[0].Status != StatusDelivered {
		t.Fatalf("got %+v", got)
	}
	want := "1,067,371 rows are now actionable. Now available: ask."
	if got[0].What != "customer email or phone number" || got[0].Effect.Text != want || !got[0].Effect.Measured {
		t.Errorf("delivered = %+v, effect %q", got[0], got[0].Effect.Text)
	}
	if bare := buildDeliveredNeed(Request{NeedID: "template:x"}); bare.What != "template:x" || bare.Effect.Text != "" {
		t.Errorf("bare = %+v", bare)
	}
}

func TestAPersonalPhoneColumnIsAContactRoute(t *testing.T) {
	cols := []Column{{Name: "client_id"}, {Name: "so_dien_thoai__h", Kind: "phone"}}
	if got := FindNeeds(Input{Rows: 2000, Columns: cols, Unlocks: ActionKinds}); len(got) != 0 {
		t.Fatalf("needs %+v", got)
	}
	if got, ok := DescribeReach(cols, 2000, true); !ok || got != "Phone numbers are kept in the personal store; campaigns can reach 2,000 people." {
		t.Fatalf("reach %q", got)
	}
	if got, _ := DescribeReach(cols, 2000, false); !strings.Contains(got, "once you confirm what each column means") {
		t.Fatalf("reach before confirm %q", got)
	}
	if _, ok := DescribeReach(cols[:1], 2000, true); ok {
		t.Fatal("reach without a contact column")
	}
}

func TestAnAppThatFitsNoColumnAsksForNone(t *testing.T) {
	catalog := Unlocker{Name: "catalog-fill", Requires: []Requirement{{ID: "description", AnyOf: []string{"description"}, What: "product description"}}}
	taxi := Input{Rows: 100, Columns: []Column{{Name: "fare_amount"}, {Name: "pu_location_id"}}, Unlocks: []Unlocker{catalog}}
	if got := FindNeeds(taxi); len(got) != 0 {
		t.Fatalf("a shop catalog app must ask taxi data for nothing: %+v", got)
	}
}
