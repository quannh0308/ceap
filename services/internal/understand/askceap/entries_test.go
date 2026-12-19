package askceap

import (
	"slices"
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/models/brain"
	"github.com/quannh0308/ceap/services/internal/models/pipeline"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

func str(s string) *string { return &s }

func understood() *pipeline.Understanding {
	rides := business.Table{Dataset: "rides", Version: 4, Rows: 1000, Key: []string{"ride_id"},
		Notes: &business.Notes{Meaning: map[string]string{"fare": "the fare in dollars"}, Personal: map[string]string{"email": "email"}},
		Columns: []dataset.ColumnProfile{
			{Name: "fare", Type: "double", RowCount: 1000, NonNullCount: 990, DistinctCount: 300},
			{Name: "payment", Type: "string", RowCount: 1000, NonNullCount: 1000, DistinctCount: 3, TopValues: []dataset.TopValue{{Value: "card", Count: 700}, {Value: "rare_kind", Count: 4}}},
			{Name: "email", Type: "string", RowCount: 1000, DistinctCount: 1000, TopValues: []dataset.TopValue{{Value: "ann@example.com", Count: 1}}},
			{Name: "ride_id", Type: "string", RowCount: 1000, DistinctCount: 1000, Min: str("R-000017"), TopValues: []dataset.TopValue{{Value: "R-000017", Count: 1}}},
		}}
	auc := 0.61
	story := &cube.Story{Dataset: "rides", Version: 4, ShapeLine: "Taxi rides.", Rows: 1000, CleanRows: 950,
		Statements: []cube.Statement{{ID: "s1", Text: "Card rides are 70% of rides.", Value: 0.7, Unit: "share", Denominator: "all rides", SQL: "SELECT 1"}},
		Rules:      []cube.RuleCount{{Name: "fare under 0", Kind: "impossible", Count: 50, Share: 0.05, Examples: []map[string]string{{"ride_id": "R-000017", "fare": "-999.25"}}}}}
	return &pipeline.Understanding{Family: home.Family{ID: "rides", Members: []home.Member{{Table: rides}}}, Hidden: map[string]bool{}, Plan: &cube.Plan{Dataset: "rides", Version: 4},
		Story: story, Models: []brain.Model{{Name: "tip", State: "ready", AUC: &auc}}}
}

func TestEntriesHoldNoExampleRowPersonalValueOrKeyValue(t *testing.T) {
	src := &Source{Unit: "ops", At: "2026-12-19", Under: understood(), Questions: &cube.Questions{Dataset: "rides", Version: 4,
		Asked: []cube.Asked{{Question: cube.Question{ID: "q1", Text: "What share pays by card?"}, Answer: cube.Answer{Text: "70% pay by card.", Strength: "observed", SQL: []string{"SELECT 2"}}}}}}
	kept, refused := BuildEntries(src)
	if len(kept) < 6 {
		t.Fatalf("only %d entries", len(kept))
	}
	kinds := map[string]bool{}
	for _, e := range kept {
		kinds[e.Meta.Kind] = true
		for _, bad := range []string{"R-000017", "-999.25", "ann@example.com", "rare_kind"} {
			if strings.Contains(e.Text, bad) {
				t.Fatalf("entry %s holds %q: %s", e.ID, bad, e.Text)
			}
		}
		if e.Meta.Version != 4 || e.Meta.Unit != "ops" || len(e.Meta.Read) == 0 || len(e.Text) > MaxEntryText {
			t.Fatalf("meta %+v", e.Meta)
		}
	}
	for _, k := range []string{KindColumn, KindPersonal, KindStory, KindFinding, KindQuestion, KindAnswer, KindModel} {
		if !kinds[k] {
			t.Fatalf("no %s entry in %v", k, kinds)
		}
	}
	if slices.Contains(Kinds, "decision") || len(Kinds) != 12 || !slices.Contains(Kinds, KindPractice) {
		t.Fatal("the kinds must be the 12 of the spec with practice, and no decision kind")
	}
	_ = refused
}

func TestAnEntryWithAPersonalValueIsRefused(t *testing.T) {
	e := Entry{Text: "Reach the owner at ann@example.com", Meta: Meta{Dataset: "rides"}}
	if CheckEntry(e, nil) == nil {
		t.Fatal("a personal value passed")
	}
	if CheckEntry(Entry{Text: "Column x holds R-000017"}, []string{"R-000017"}) == nil {
		t.Fatal("a key value passed")
	}
	if CheckEntry(Entry{Text: strings.Repeat("a", MaxEntryText+1)}, nil) == nil {
		t.Fatal("a long text passed")
	}
}

func TestAnEntryIsReadableOnlyWhenEveryDatasetItReadIsInReach(t *testing.T) {
	e := Entry{Meta: Meta{Dataset: "a", Read: []string{"a", "b"}}}
	if e.Readable([]string{"a"}) || !e.Readable([]string{"a", "b"}) {
		t.Fatal("readable")
	}
}
