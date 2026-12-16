package enrich

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/quannh0308/ceap/services/internal/act/chooser"
	"github.com/quannh0308/ceap/services/internal/platform/appkit/ragenrich"
	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

func TestMaskRecordHidesPIIColumnsAndScrubsContacts(t *testing.T) {
	got := MaskRecord(map[string]string{"customer_id": "17850", "note": "call +44 20 7946 0958 or ann@example.org", "price": "2.55"}, []string{"customer_id"})
	if got["customer_id"] != PIIMask || got["price"] != "2.55" || strings.Contains(got["note"], "ann@") || strings.Contains(got["note"], "7946") {
		t.Fatalf("masked %v", got)
	}
}

func TestNoPIIColumnValueReachesTheRecord(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		pii := rapid.StringMatching(`Z[0-9Q]{3,12}`).Draw(t, "pii")
		other := rapid.StringMatching(`[a-y ]{0,20}`).Draw(t, "other")
		got := MaskRecord(map[string]string{"email": pii, "name": pii, "text": other}, []string{"email", "name"})
		for _, v := range got {
			if strings.Contains(v, pii) {
				t.Fatalf("pii %q leaked in %v", pii, got)
			}
		}
	})
}

func TestFormatCitationsListsEachPassage(t *testing.T) {
	got := FormatCitations([]ragenrich.Citation{{SourceID: "85123A", DatasetID: "cat", Offset: 4, Text: "white\n heart"}})
	if got != "grounded in 1 passages\ncat/85123A@4: white heart" {
		t.Fatalf("%q", got)
	}
	if NormalizeValue("  White  Heart. ") != "white heart" || IndexName("dev", "p") != "ceap-dev-p" {
		t.Fatal("helpers")
	}
}

func TestFindAppNeedsAnEnabledInstallWithAStack(t *testing.T) {
	deps := newFixture().deps.Apps
	if _, ok, err := FindApp(context.Background(), deps, "rag-enrich"); !ok || err != nil {
		t.Fatalf("installed %v %v", ok, err)
	}
	if _, ok, _ := FindApp(context.Background(), deps, "slack-ask"); ok {
		t.Fatal("found an app that is not installed")
	}
	deps.Installs = fakeInstalls{err: errBoom}
	if _, _, err := FindApp(context.Background(), deps, "rag-enrich"); !errors.Is(err, errBoom) {
		t.Fatalf("installs err %v", err)
	}
	deps = newFixture().deps.Apps
	deps.Secrets = fakeSecrets{err: errBoom}
	if _, _, err := FindApp(context.Background(), deps, "rag-enrich"); !errors.Is(err, errBoom) {
		t.Fatalf("key err %v", err)
	}
}

func liveFixture() *fixture {
	f := newFixture()
	f.rows.gaps = [][]string{{"85123A", "85123A", "2.55", "17850", "1"}, {"22142", "22142", "3.42", "13047", "1"}}
	f.rows.masked = [][]string{{"20266", "20266", "4.09", "16254", "IVORY WOOD BAG", "1"}, {"20308", "20308", "8.04", "16254", "ZINC LACE CLOCK", "1"}}
	f.app.fills["85123A"] = fill("WHITE HANGING HEART T-LIGHT HOLDER", 0.93, 0.00012)
	f.app.fills["20266"] = fill("Ivory wood bag.", 0.9, 0.0001)
	f.app.fills["20308"] = fill("ZINC LACE BOX", 0.9, 0.0001)
	return f
}

func gapsOf(subjects ...string) []chooser.Gap {
	out := make([]chooser.Gap, len(subjects))
	for i, s := range subjects {
		out[i] = chooser.Gap{GapID: "g-" + s, Subject: s, Field: "description", Eligible: true}
	}
	return out
}

func TestALiveRunFillsFromTheAppAndFallsThroughOnNoFill(t *testing.T) {
	f := liveFixture()
	e := NewEstimator(f.deps, buildSpec(2))
	got, err := e.EstimateGaps(context.Background(), buildRun(store.ModeLive), enrichAction(), gapsOf("85123A", "22142", "99999"))
	if err != nil {
		t.Fatal(err)
	}
	a := got["g-85123A"]
	if !a.Applies || a.Value != "WHITE HANGING HEART T-LIGHT HOLDER" || a.Confidence != 0.93 || !strings.HasPrefix(a.Source, CitationsHeader) {
		t.Fatalf("fill %+v", a)
	}
	if got["g-22142"].Applies || got["g-22142"].Note != "no_fill_no_passages" || got["g-99999"].Note != NoteNoRecord {
		t.Fatalf("no fills %+v %+v", got["g-22142"], got["g-99999"])
	}
	s := e.Summarize([]chooser.Proposal{{Kind: Kind}})
	if s.Calls != 4 || s.Fills != 3 || s.NoFill[ragenrich.NoFillNoPassages] != 1 || s.EstimatedUSD != 0 || s.SpentUSD != 0.00033 || s.CapUSD != 2 {
		t.Fatalf("summary %+v", s)
	}
	m := s.Masked[0]
	if m.Masked != 2 || m.Filled != 2 || m.Correct != 1 || m.Accuracy != 0.5 || !m.SmallSample {
		t.Fatalf("masked %+v", m)
	}
	if f.app.badSig || math.Abs(f.spend.total-0.00033) > 1e-12 {
		t.Fatalf("bad signature %v spend %v", f.app.badSig, f.spend.total)
	}
	for _, r := range f.app.requests {
		record, _ := r.Gap["record"].(map[string]any)
		if record["customer_id"] != PIIMask || r.Gap["index"] != "ceap-dev-catalog-fill" {
			t.Fatalf("request %+v", r.Gap)
		}
	}
}

func TestAMaskedCheckNeverSeesItsOwnPassage(t *testing.T) {
	f := liveFixture()
	e := NewEstimator(f.deps, buildSpec(2))
	if _, err := e.EstimateGaps(context.Background(), buildRun(store.ModeDryRun), enrichAction(), gapsOf("85123A")); err != nil {
		t.Fatal(err)
	}
	for _, r := range f.app.requests {
		ex, _ := r.Gap["exclude"].(map[string]any)
		if ex["datasetId"] != "online_retail" || ex["sourceId"] != r.Gap["subject"] {
			t.Fatalf("masked request %+v", r.Gap)
		}
	}
}

func TestADryRunCallsOnlyTheMaskedCheckAndEstimatesTheCost(t *testing.T) {
	f := liveFixture()
	e := NewEstimator(f.deps, buildSpec(2))
	got, err := e.EstimateGaps(context.Background(), buildRun(store.ModeDryRun), enrichAction(), gapsOf("85123A", "22142"))
	if err != nil || f.app.kinds()[Kind] != 2 {
		t.Fatalf("err %v calls %v", err, f.app.kinds())
	}
	if est := got["g-22142"]; !est.Applies || est.Confidence != 0.5 || est.Value != "" {
		t.Fatalf("dry estimate %+v", est)
	}
	s := e.Summarize([]chooser.Proposal{{Kind: Kind}, {Kind: Kind}, {Kind: "ask"}})
	if s.EstimatedUSD != 0.0004 || s.CostPerCallUSD != 0.0002 {
		t.Fatalf("summary %+v", s)
	}
}

func TestADryRunWithNoCorrectMaskedFillProposesNothing(t *testing.T) {
	f := liveFixture()
	f.app.fills = map[string]ragenrich.FillResult{}
	got, err := NewEstimator(f.deps, buildSpec(2)).EstimateGaps(context.Background(), buildRun(store.ModeDryRun), enrichAction(), gapsOf("85123A"))
	if err != nil || got["g-85123A"].Applies || got["g-85123A"].Note != NoteNoneCorrect {
		t.Fatalf("estimate %+v err %v", got, err)
	}
	f.rows.masked = nil
	got, _ = NewEstimator(f.deps, buildSpec(2)).EstimateGaps(context.Background(), buildRun(store.ModeDryRun), enrichAction(), gapsOf("85123A"))
	if est := got["g-85123A"]; !est.Applies || est.Confidence != 0.2 {
		t.Fatalf("no masked sample falls back to the prior: %+v", est)
	}
}

func TestTheDailyCapStopsCallsAndTheGapsFallThrough(t *testing.T) {
	f := liveFixture()
	f.spend.total = 1.99999
	e := NewEstimator(f.deps, buildSpec(2))
	got, err := e.EstimateGaps(context.Background(), buildRun(store.ModeLive), enrichAction(), gapsOf("85123A", "22142"))
	if err != nil {
		t.Fatal(err)
	}
	s := e.Summarize(nil)
	over := 0
	for _, est := range got {
		if est.Note == NoteOverBudget {
			over++
		}
	}
	if s.OverBudget == 0 || over == 0 || f.spend.total > 2 {
		t.Fatalf("summary %+v estimates %+v spend %v", s, got, f.spend.total)
	}
}

func TestSpendNeverPassesTheCapWhenCallsCostAtMostTheirEstimate(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		f := newFixture()
		n := rapid.IntRange(1, 30).Draw(t, "gaps")
		subjects := make([]string, n)
		for i := range subjects {
			subjects[i] = fmt.Sprintf("s%d", i)
			f.rows.gaps = append(f.rows.gaps, []string{subjects[i], subjects[i], "1", "c", "1"})
			f.app.fills[subjects[i]] = fill("v", 0.9, rapid.Float64Range(0, 0.0002).Draw(t, "cost"))
		}
		capUSD := rapid.Float64Range(0, 0.005).Draw(t, "cap")
		e := NewEstimator(f.deps, buildSpec(capUSD))
		if _, err := e.EstimateGaps(context.Background(), buildRun(store.ModeLive), enrichAction(), gapsOf(subjects...)); err != nil {
			t.Fatal(err)
		}
		if f.spend.total > capUSD+1e-12 {
			t.Fatalf("spent %v over cap %v", f.spend.total, capUSD)
		}
	})
}

func TestAnAppThatIsNotInstalledOrFailsLeavesNotes(t *testing.T) {
	f := liveFixture()
	f.deps.Apps.Installs = fakeInstalls{}
	got, err := NewEstimator(f.deps, buildSpec(2)).EstimateGaps(context.Background(), buildRun(store.ModeLive), enrichAction(), gapsOf("85123A"))
	if err != nil || got["g-85123A"].Note != NoteNotInstalled {
		t.Fatalf("estimate %+v err %v", got, err)
	}
	f = liveFixture()
	f.app.fail = true
	e := NewEstimator(f.deps, buildSpec(2))
	got, err = e.EstimateGaps(context.Background(), buildRun(store.ModeLive), enrichAction(), gapsOf("85123A"))
	if err != nil || got["g-85123A"].Note != NoteAppFailed || e.Summarize(nil).Masked[0].Masked != 0 {
		t.Fatalf("estimate %+v err %v", got, err)
	}
	f.app.fail, f.app.reply = false, "not json"
	got, _ = NewEstimator(f.deps, buildSpec(2)).EstimateGaps(context.Background(), buildRun(store.ModeLive), enrichAction(), gapsOf("85123A"))
	if got["g-85123A"].Note != NoteAppFailed {
		t.Fatalf("bad reply %+v", got)
	}
}

func TestOnlyTheFirstGapsOfARunAreCalled(t *testing.T) {
	f := newFixture()
	subjects := make([]string, MaxCallsPerRun+3)
	for i := range subjects {
		subjects[i] = fmt.Sprintf("s%d", i)
		f.rows.gaps = append(f.rows.gaps, []string{subjects[i], subjects[i], "1", "c", "1"})
	}
	got, err := NewEstimator(f.deps, buildSpec(5)).EstimateGaps(context.Background(), buildRun(store.ModeLive), enrichAction(), gapsOf(subjects...))
	if err != nil || got["g-"+subjects[MaxCallsPerRun]].Note != NoteOverRunLimit || f.app.kinds()[Kind] != MaxCallsPerRun {
		t.Fatalf("err %v calls %v", err, f.app.kinds())
	}
}

func TestEstimatorErrorsStopTheRun(t *testing.T) {
	f := liveFixture()
	f.rows.err = errBoom
	if _, err := NewEstimator(f.deps, buildSpec(2)).EstimateGaps(context.Background(), buildRun(store.ModeLive), enrichAction(), gapsOf("85123A")); !errors.Is(err, ErrQueryFailed) {
		t.Fatalf("query err %v", err)
	}
	f = liveFixture()
	f.spend.err = errBoom
	if _, err := NewEstimator(f.deps, buildSpec(2)).EstimateGaps(context.Background(), buildRun(store.ModeLive), enrichAction(), gapsOf("85123A")); !errors.Is(err, errBoom) {
		t.Fatalf("spend err %v", err)
	}
	f = liveFixture()
	f.deps.Profiles = fakeProfiles{cols: []string{"stock_code"}}
	if _, err := NewEstimator(f.deps, buildSpec(2)).EstimateGaps(context.Background(), buildRun(store.ModeLive), enrichAction(), gapsOf("85123A")); !errors.Is(err, ErrUnknownField) {
		t.Fatalf("field err %v", err)
	}
	f = liveFixture()
	f.deps.Datasets = fakeDatasets{err: errBoom}
	if _, err := NewEstimator(f.deps, buildSpec(2)).EstimateGaps(context.Background(), buildRun(store.ModeLive), enrichAction(), gapsOf("85123A")); !errors.Is(err, errBoom) {
		t.Fatalf("dataset err %v", err)
	}
	if NewEstimator(f.deps, buildSpec(2)).Summarize(nil) != nil {
		t.Fatal("a summary without a call")
	}
}

func TestAUnitAILimitStopsTheCallsAndAReadErrorFails(t *testing.T) {
	f := liveFixture()
	f.deps.Limit = func(context.Context, string, float64) error {
		return &org.LimitError{Kind: org.KindAI, Unit: "u_retail", UnitName: "Retail", Limit: 1}
	}
	e := NewEstimator(f.deps, buildSpec(2))
	got, err := e.EstimateGaps(context.Background(), buildRun(store.ModeLive), enrichAction(), gapsOf("85123A"))
	if err != nil || got["g-85123A"].Note != NoteOverBudget || e.Summarize(nil).OverBudget == 0 || f.spend.total != 0 {
		t.Fatalf("estimate %+v err %v spend %v", got, err, f.spend.total)
	}
	f.deps.Limit = func(context.Context, string, float64) error { return errors.New("table down") }
	if _, err := NewEstimator(f.deps, buildSpec(2)).EstimateGaps(context.Background(), buildRun(store.ModeLive), enrichAction(), gapsOf("85123A")); err == nil {
		t.Fatal("a read error must fail the estimate")
	}
}
