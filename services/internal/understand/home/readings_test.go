package home

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/understand/business"
)

func hasIssue(issues []Issue, id string) bool {
	return slices.ContainsFunc(issues, func(i Issue) bool { return i.ID == id })
}

func TestEmptyMeansNoneIsProposedFromTheDataAndConfirmedByAPerson(t *testing.T) {
	x := copyFacts(t, "card")
	readings := FindReadings(x.Family)
	stolen := slices.IndexFunc(readings, func(r Reading) bool { return r.Column == "stolen_at" })
	errs := slices.IndexFunc(readings, func(r Reading) bool { return r.Column == "errors" })
	if stolen < 0 || readings[stolen].Reason != `stolen at is filled only where kind is "stolen card" (981 rows)` || readings[stolen].Named {
		t.Fatalf("stolen_at %+v", readings)
	}
	if errs < 0 || !readings[errs].Named || readings[errs].Empty != 24_466_074 {
		t.Fatalf("errors %+v", readings)
	}
	if !hasIssue(x.Issues, "empty:card_episodes:stolen_at") {
		t.Fatal("a reading from counts stays a gap until a person confirms it")
	}
	before := Completeness(x.Family)
	x.Family.Readings = map[string]string{"card_episodes:stolen_at": MeaningNone}
	if hasIssue(FindIssues(x.Family, nil, nil), "empty:card_episodes:stolen_at") || Completeness(x.Family) <= before {
		t.Fatal("a confirmed reading is not a gap and does not lower completeness")
	}
	x.Family.Readings = map[string]string{"card_history:errors": MeaningGap}
	if r := FindReadings(x.Family); r[slices.IndexFunc(r, func(r Reading) bool { return r.Column == "errors" })].State != ReadingRejected {
		t.Fatal("a rejected reading says so")
	}
}

func TestColumnsFilledInAlmostNoRowsAreNotCollected(t *testing.T) {
	x := copyFacts(t, "nyc_yellow")
	got := FindAbsent(x.Family)
	if len(got) != 2 || got[0].Column != "congestion_surcharge" || got[0].Filled != 30 || got[1].Column != "airport_fee" || got[1].Filled != 1 {
		t.Fatalf("absent %+v", got)
	}
	for _, id := range []string{"empty:nyc_yellow:congestion_surcharge", "empty:nyc_yellow:airport_fee"} {
		if hasIssue(x.Issues, id) {
			t.Errorf("%s is not collected, not a gap", id)
		}
	}
}

type memBlobs map[string][]byte

func (m memBlobs) PutBlob(_ context.Context, pk, sk string, body []byte, _ time.Time) error {
	m[pk+sk] = body
	return nil
}

func (m memBlobs) GetBlob(_ context.Context, pk, sk string) (body []byte, found bool, err error) {
	b, ok := m[pk+sk]
	return b, ok, nil
}

func TestChoicesAreKeptPerFamilyMainTable(t *testing.T) {
	b, ctx := memBlobs{}, context.Background()
	if err := WriteChoice(ctx, b, "card_episodes", "card_episodes", "stolen_at", MeaningNone, time.Unix(0, 0)); err != nil {
		t.Fatal(err)
	}
	if err := WriteChoice(ctx, b, "card_episodes", "card_history", "errors", "maybe", time.Unix(0, 0)); err == nil {
		t.Fatal("only none or gap")
	}
	got, err := ReadChoices(ctx, b, "card_episodes")
	if err != nil || got["card_episodes:stolen_at"] != MeaningNone || len(got) != 1 {
		t.Fatalf("choices %v %v", got, err)
	}
}

func TestAColumnNotCollectedBeforeADateIsAGapOnlyAfterIt(t *testing.T) {
	x := copyFacts(t, "nyc_yellow")
	before := Completeness(x.Family)
	x.Family.Collected = []business.Collected{{Dataset: "nyc_yellow", Column: "improvement_surcharge", Since: "2015-01-01", RowsBefore: 50_000_000}}
	issues := FindIssues(x.Family, nil, nil)
	i := slices.IndexFunc(issues, func(i Issue) bool { return i.ID == "empty:nyc_yellow:improvement_surcharge" })
	if i < 0 || issues[i].Count != 3_750_503 || Completeness(x.Family) <= before {
		t.Fatalf("issue %+v", issues)
	}
	x.Family.Collected[0].RowsBefore = 53_750_000
	if hasIssue(FindIssues(x.Family, nil, nil), "empty:nyc_yellow:improvement_surcharge") {
		t.Fatal("a few hundred empty rows after the start are under 0.1%: no gap")
	}
	if a := FindAbsent(x.Family); a[len(a)-1].Since != "2015-01-01" {
		t.Fatalf("absent %+v", a)
	}
}

func TestACodeTheSourceWritesAsABlankReadsEmptyAsNoCode(t *testing.T) {
	x := copyFacts(t, "fin")
	r := FindReadings(x.Family)
	k := slices.IndexFunc(r, func(r Reading) bool { return r.Dataset == "fin_trans" && r.Column == "k_symbol" })
	if k < 0 || !r[k].Named || r[k].Reason != "k symbol is a code that the source already writes as a blank on 53,433 rows, so an empty value means no code" {
		t.Fatalf("k_symbol %+v", r)
	}
	for _, is := range FindIssues(x.Family, nil, nil) {
		if is.ID == "empty:fin_trans:k_symbol" && is.ActionID != "" {
			t.Fatalf("a blank code asks for no data: %+v", is)
		}
	}
}

func TestAQualityFlagReadsEmptyAsNoFlag(t *testing.T) {
	for name, want := range map[string]bool{"q_flag": true, "m_flag": true, "flags": true, "errors": true, "flag": false, "flagged_at": false, "obs_time": false} {
		if ListsProblems(name) != want {
			t.Errorf("%s: want %v", name, want)
		}
	}
}

func TestAHandfulOfBlanksAsksForNothingAndAFewMissingKeysAreNotHigh(t *testing.T) {
	x := copyFacts(t, "nyc_yellow")
	m := &x.Family.Members[0]
	col := slices.IndexFunc(m.Columns, func(c dataset.ColumnProfile) bool { return c.Name == "improvement_surcharge" })
	m.Columns[col].NullCount = 3
	issues := FindIssues(x.Family, nil, nil)
	i := slices.IndexFunc(issues, func(i Issue) bool { return i.ID == "empty:nyc_yellow:improvement_surcharge" })
	if i < 0 || issues[i].Expected == "" || issues[i].ActionID != "" || issues[i].Severity != SeverityLow || slices.ContainsFunc(OpenIssues(issues), func(o Issue) bool { return o.ID == issues[i].ID }) {
		t.Fatalf("3 blanks %+v", issues)
	}
	if scaleSeverity(SeverityHigh, 0.005) != SeverityMedium || scaleSeverity(SeverityHigh, 0.2) != SeverityHigh || scaleSeverity(SeverityLow, 0.5) != SeverityLow {
		t.Fatal("severity scales with the share")
	}
}
