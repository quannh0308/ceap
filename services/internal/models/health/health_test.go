package health

import (
	"strings"
	"testing"
)

func record(state string, n int) Record {
	ks := 0.31
	return Record{Ref: "low-score-risk@shop", DataVersion: 4, Replay: "planted", State: state, Reason: "the same flag on 2 data versions in a row: drift:days_to_delivery",
		Drift: Drift{Records: &n, Features: []Feature{{Feature: "days_to_delivery", State: Drifted, PSI: 0.4, KS: &ks}, {Feature: "price", State: "stable"}}},
		Skew:  map[string]Skew{"days_late": {Skewed: true}, "price": {}}}
}

func TestNoRecordIsNotMonitoredYet(t *testing.T) {
	if l := LineOf(nil); l.State != NotMonitored || l.Reason != NotYet {
		t.Fatalf("line %+v", l)
	}
	cards := Cards(nil, 0, "")
	if len(cards) != 5 || cards[0].State != "not_run" || cards[0].Text != NotYet {
		t.Fatalf("cards %+v", cards)
	}
}

func TestVerdictLeadsWithTheStateAndNamesThePlantedVersion(t *testing.T) {
	r := record(Attention, 3000)
	if v := Verdict(&r); !strings.HasPrefix(v, "Needs attention on data version 4 (planted)") {
		t.Fatalf("verdict %q", v)
	}
	if CountDrifted(&r) != 1 || strings.Join(SkewedFeatures(&r), ",") != "days_late" {
		t.Fatalf("drifted %d skew %v", CountDrifted(&r), SkewedFeatures(&r))
	}
	if c := Cards(&r, 3, ""); c[0].State != "attention" || c[4].State != "done" {
		t.Fatalf("cards %+v", c)
	}
}

func TestTooFewRecordsSaysHowMany(t *testing.T) {
	r := record(NotMonitored, 52)
	r.Drift.TooFew = true
	if v := Verdict(&r); v != "Too few records to judge on data version 4 (planted) (52, need 500)." {
		t.Fatalf("verdict %q", v)
	}
}

func TestShadowCardNamesTheChallenger(t *testing.T) {
	r := record(Healthy, 3000)
	if c := Cards(&r, 0, "")[1]; c.State != "not_run" || !strings.HasPrefix(c.Text, "No challenger") {
		t.Fatalf("card %+v", c)
	}
	v := 2
	r.Shadow = Shadow{Challenger: &v, Scored: 3000}
	if c := Cards(&r, 0, "the version kept for roll back")[1]; c.State != "done" || !strings.Contains(c.Text, "Version 2, the version kept for roll back, scored 3,000 records") {
		t.Fatalf("card %+v", c)
	}
}

func TestWordsNamesTheFlags(t *testing.T) {
	got := Words("the same flag on 2 data versions in a row: concept, drift:days_late, drift:chance")
	if got != "the same flag on 2 data versions in a row: concept drift, days late against the promised date, the model's chances" {
		t.Fatalf("got %q", got)
	}
}

func TestGateCardNamesTheChampionPointerNotTheMeasuredVersion(t *testing.T) {
	r := record(Watch, 3000)
	r.ModelVersion = 21
	c := Cards(&r, 23, "")[4]
	if c.Text != "Version 23 passed the bar and is the champion. This check measured version 21." {
		t.Fatalf("card %q", c.Text)
	}
	r.ModelVersion = 23
	if c := Cards(&r, 23, "")[4]; c.Text != "Version 23 passed the bar and is the champion." {
		t.Fatalf("card %q", c.Text)
	}
}
