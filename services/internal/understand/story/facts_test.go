package story

import (
	"context"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/llm"
	"github.com/quannh0308/ceap/services/internal/understand/check"
)

type memoryChecks struct{ list []check.Check }

func (m *memoryChecks) ListChecks(context.Context, string) ([]check.Check, error) { return m.list, nil }

func (m *memoryChecks) PutCheck(_ context.Context, _ string, c check.Check) error {
	m.list = append(m.list, c)
	return nil
}

func TestBuildFactsKeepsCountsAndHidesPersonalValues(t *testing.T) {
	low, high := "2009-12-01 07:45:00", "2011-12-09 12:50:00"
	cols := []dataset.ColumnProfile{
		{Name: "invoice_date", Type: "timestamp", Min: &low, Max: &high, DistinctCount: 47635},
		{Name: "country", Type: "string", DistinctCount: 43, TopValues: []dataset.TopValue{{Value: "United Kingdom"}, {Value: "EIRE"}}},
		{Name: "customer_id", Type: "string", DistinctCount: 30, TopValues: []dataset.TopValue{{Value: "12346"}}},
	}
	findings := []check.Finding{{Kind: "not_empty", Column: "description", Failing: 4382}, {Kind: "fresh", Column: "x"}}
	f := BuildFacts(dataset.Dataset{RowCount: 1067371}, cols, []string{"customer_id"}, findings, []string{"catalog-fill: fill"}, []check.Use{{Template: "catalog-fill", Text: "Fill the 4,382 missing descriptions (catalog-fill)."}})
	if f.Rows != "1,067,371" || f.From != "Dec 2009" || f.To != "Dec 2011" || len(f.Findings) != 1 || f.Findings[0].Rows != "4,382" {
		t.Fatalf("facts %+v", f)
	}
	if len(f.TopValues) != 1 || f.TopValues[0].Column != "country" || f.Distinct[1].Count != "43" {
		t.Fatalf("top values %+v distinct %+v", f.TopValues, f.Distinct)
	}
}

func TestGroundStoryDropsAStoryWithANumberThatIsNotInTheFacts(t *testing.T) {
	facts := `{"rows":"1,067,371","from":"Dec 2009","distinct":[{"column":"country","count":"43"}]}`
	ok := dataset.Schema{About: []string{"1,067,371 product lines in 43 countries since Dec 2009."}, GoodFor: []string{"Filling 12 gaps", "Asking customers"}}
	GroundStory(&ok, facts)
	if len(ok.About) != 1 || len(ok.GoodFor) != 1 || ok.GoodFor[0] != "Asking customers" {
		t.Fatalf("grounded %+v", ok)
	}
	bad := dataset.Schema{About: []string{"About 1.1 million lines in 42 countries."}, Summary: "x"}
	GroundStory(&bad, facts)
	if bad.About != nil || bad.Summary != "" || !strings.Contains(bad.Reasons[0], "not in the facts") {
		t.Fatalf("bad %+v", bad)
	}
}

func TestGroundStoryDropsAStoryThatQuotesAValueThatIsNotInTheFacts(t *testing.T) {
	facts := `{"rows":"99,441","topValues":[{"column":"customer_state","values":["SP","RJ"]}]}`
	tests := []struct {
		name string
		text string
		kept bool
	}{
		{"value in the facts", "The customer's most common state is 'SP'.", true},
		{"column name in the facts", "Each customer has a \"customer state\".", true},
		{"value not in the facts", "The customer's most common state is 'AA'.", false},
		{"curly quotes", "The most common state is “AA”.", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := dataset.Schema{About: []string{tt.text}, Summary: "99,441 customers.", GoodFor: []string{"Asking people in 'AA'", "Asking customers"}}
			GroundStory(&s, facts)
			if got := s.About != nil && s.Summary != ""; got != tt.kept {
				t.Fatalf("kept = %v, want %v: %+v", got, tt.kept, s)
			}
			if len(s.GoodFor) != 1 || s.GoodFor[0] != "Asking customers" {
				t.Fatalf("good for %+v", s.GoodFor)
			}
		})
	}
}

func TestProposeSchemaSendsFactsAndStoresValidProposedChecks(t *testing.T) {
	rig := newProposeRig(5)
	store := &memoryChecks{list: []check.Check{{ID: check.ProposedCheckID("stock_code <> ''"), Status: check.StatusRejected}}}
	rig.deps.Checks = store
	rig.deps.Apps = []string{"catalog-fill: Fill missing descriptions"}
	rig.labeler.labels.Checks = []llm.ProposedCheck{
		{Kind: "rule", Column: "stock_code", Rule: "length(stock_code) >= 5", Explain: "Codes have five characters or more."},
		{Kind: "rule", Column: "stock_code", Rule: "stock_code <> ''", Explain: "Rejected before."},
		{Kind: "rule", Column: "stock_code", Rule: "stock_code IN (SELECT x FROM other)", Explain: "Reads another table."},
	}
	if _, err := ProposeSchema(context.Background(), rig.deps, "online_retail", 2); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(rig.labeler.prompts[0].User, `"facts":{"rows":"3,000"`) || !strings.Contains(rig.labeler.prompts[0].User, "catalog-fill") {
		t.Fatalf("prompt %s", rig.labeler.prompts[0].User)
	}
	if len(store.list) != 2 || store.list[1].Rule != "length(stock_code) >= 5" || store.list[1].Status != check.StatusProposed {
		t.Fatalf("stored %+v", store.list)
	}
	if !strings.Contains(rig.logs.String(), "proposed check dropped") {
		t.Fatalf("logs %s", rig.logs)
	}
}

type fakeCounter struct {
	rows    int64
	matches []int64
	err     error
	rules   []string
}

func (f *fakeCounter) CountMatches(_ context.Context, _ dataset.Dataset, rules []string) (rows int64, matches []int64, err error) {
	f.rules = rules
	return f.rows, f.matches, f.err
}

func TestProposeSchemaKeepsOnlyChecksThatSplitTheRows(t *testing.T) {
	rig := newProposeRig(5)
	store := &memoryChecks{}
	counter := &fakeCounter{rows: 3000, matches: []int64{3000, 61}}
	rig.deps.Checks, rig.deps.Counter = store, counter
	rig.labeler.labels.Checks = []llm.ProposedCheck{
		{Kind: "rule", Column: "stock_code", Rule: "length(stock_code) >= 0", Explain: "Every row."},
		{Kind: "expected", Column: "stock_code", Rule: "stock_code LIKE 'C%'", Explain: "Cancellations."},
	}
	if _, err := ProposeSchema(context.Background(), rig.deps, "online_retail", 2); err != nil {
		t.Fatal(err)
	}
	if len(counter.rules) != 2 || len(store.list) != 1 || *store.list[0].Matches != 61 || store.list[0].Rows != 3000 {
		t.Fatalf("stored %+v rules %v", store.list, counter.rules)
	}
	if !strings.Contains(rig.logs.String(), "tells nothing") {
		t.Fatalf("logs %s", rig.logs)
	}
}

func TestProposeSchemaDropsChecksWhenTheyCannotBeMeasured(t *testing.T) {
	rig := newProposeRig(5)
	store := &memoryChecks{}
	rig.deps.Checks, rig.deps.Counter = store, &fakeCounter{err: dataset.ErrQueryFailed}
	rig.labeler.labels.Checks = []llm.ProposedCheck{{Kind: "rule", Column: "stock_code", Rule: "stock_code <> ''", Explain: "x"}}
	if _, err := ProposeSchema(context.Background(), rig.deps, "online_retail", 2); err != nil {
		t.Fatal(err)
	}
	if len(store.list) != 0 {
		t.Fatalf("stored %+v", store.list)
	}
}

func TestBuildFactsGivesFindingExamplesWithoutPersonalData(t *testing.T) {
	findings := []check.Finding{{Kind: "pattern", Column: "invoice", Failing: 19494,
		Examples: []map[string]string{{"invoice": "C489449", "stock_code": "22087"}, {"invoice": "C489449"}, {"invoice": "C489459"}}},
		{Kind: "not_empty", Column: "customer_id", Failing: 3, Examples: []map[string]string{{"customer_id": "(personal data)"}}}}
	f := BuildFacts(dataset.Dataset{RowCount: 10}, nil, []string{"customer_id"}, findings, nil, nil)
	got := strings.Join(f.Findings[0].Examples, ",")
	if got != "C489449,C489459" || f.Findings[1].Examples != nil {
		t.Fatalf("examples %q", got)
	}
}

func TestReadBoundsSkipsTextColumns(t *testing.T) {
	lo, hi, word := "-80995", "80995", "A"
	b := ReadBounds([]dataset.ColumnProfile{{Name: "quantity", Min: &lo, Max: &hi}, {Name: "country", Min: &word, Max: &word}, {Name: "x"}})
	if len(b) != 1 || b["quantity"].Min != -80995 {
		t.Fatalf("bounds %+v", b)
	}
}

func TestProposeSchemaDropsStoredProposalsThatOnlyRestateAColumn(t *testing.T) {
	rig := newProposeRig(5)
	near := int64(2999)
	store := &memoryChecks{list: []check.Check{{ID: "old", Kind: "expected", Rule: "stock_code <> 'X'", Status: check.StatusProposed, Matches: &near, Rows: 3000}}}
	rig.deps.Checks, rig.deps.Counter = store, &fakeCounter{rows: 3000, matches: []int64{61}}
	rig.labeler.labels.Checks = []llm.ProposedCheck{{Kind: "expected", Column: "stock_code", Rule: "stock_code LIKE 'C%'", Explain: "Cancellations."}}
	if _, err := ProposeSchema(context.Background(), rig.deps, "online_retail", 2); err != nil {
		t.Fatal(err)
	}
	if len(store.list) != 3 || store.list[2].ID != "old" || store.list[2].Status != check.StatusDropped {
		t.Fatalf("stored %+v", store.list)
	}
}

type fixedFindings []check.Finding

func (f fixedFindings) ListFindings(context.Context, string, int) ([]check.Finding, error) {
	return f, nil
}

func TestRefreshStoryKeepsOnlyTheUsesThatFitTheData(t *testing.T) {
	rig := newProposeRig(20)
	rig.repo.versions[2] = dataset.Dataset{ID: "online_retail", Version: 2, Status: dataset.StatusReady,
		Schema: dataset.Schema{Status: dataset.SchemaConfirmed, EntityKey: []string{"stock_code"}, RowNoun: "product line"}}
	rig.deps.Findings = fixedFindings{{Kind: "not_empty", Column: "description", Failing: 3000, Share: 1}}
	rig.labeler.labels.Story = llm.Story{About: []string{"Each row is one product line."},
		GoodFor: []string{"fraud-check: Hold risky payments.", "Fill in the 3,000 blank descriptions (catalog-fill)."}}
	got, err := RefreshStory(context.Background(), rig.deps, "online_retail", 2)
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff([]string{"Fill in the 3,000 blank descriptions (catalog-fill)."}, got.GoodFor); diff != "" {
		t.Fatal(diff)
	}
	if !strings.Contains(rig.labeler.prompts[0].User, `"uses":["Fill the 3,000 missing descriptions from other rows with the same stock code (catalog-fill)."]`) {
		t.Fatalf("prompt %s", rig.labeler.prompts[0].User)
	}
}
