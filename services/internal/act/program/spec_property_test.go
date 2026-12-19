package program

import (
	"slices"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"pgregory.net/rapid"
)

var (
	genName    = rapid.StringMatching(`[a-z][a-z0-9_]{2,15}`)
	genProgram = rapid.StringMatching(`[a-z][a-z0-9-]{2,20}`)
)

func drawAction(t *rapid.T, kind string) Action {
	a := Action{Kind: kind}
	if rapid.Bool().Draw(t, "hasCost") {
		c := rapid.Float64Range(0, 1).Draw(t, "cost")
		a.Cost = &c
	}
	switch kind {
	case "auto_fill":
		a.Method = "lookup_same_key"
		if rapid.Bool().Draw(t, "hasConfidence") {
			c := rapid.Float64Range(0, 1).Draw(t, "confidence")
			a.MinConfidence = &c
		}
	case "hold":
		score, hours := rapid.Float64Range(0, 1).Draw(t, "minScore"), rapid.IntRange(1, 168).Draw(t, "hours")
		a.MinScore, a.MaxHoldHours = &score, &hours
		a.OnTimeout = rapid.SampledFrom(HoldTimeouts).Draw(t, "onTimeout")
		a.OnError = rapid.SampledFrom(HoldErrors).Draw(t, "onError")
	case "fix", "route":
		drawRerunFields(t, &a)
	case "guidance":
		a.Mode, a.Arguments = "webhook", map[string]string{"zones": "161,237", "hours": "weekdays 7:00 to 18:59"}
	case "enrich":
		a.Method = "app:rag-enrich/grounded"
	case KindPriceTest:
		a.Mode, a.Arguments = PriceTestLetter, drawLetterArguments(t)
	case "hand_off":
		a.To = rapid.SampledFrom(HandOffTargets).Draw(t, "to")
		a.Format = rapid.SampledFrom(HandOffFormats).Draw(t, "format")
		a.Suggested = "win_back_offer"
	case "ask":
		a.Who = genName.Draw(t, "who")
		a.Channel = rapid.SampledFrom(AskChannels).Draw(t, "channel")
		if rapid.Bool().Draw(t, "hasResponse") {
			r := rapid.Float64Range(0, 1).Draw(t, "response")
			a.ExpectedResponse = &r
		}
	}
	return a
}

func drawLetterArguments(t *rapid.T) map[string]string {
	args, err := priceTestArguments(letterTest())
	if err != nil {
		t.Fatal(err)
	}
	return args
}

func drawRerunFields(t *rapid.T, a *Action) {
	if a.Kind == "route" {
		a.Mode, a.Server, a.Tool = "mcp", genName.Draw(t, "server"), genName.Draw(t, "tool")
		return
	}
	n := rapid.IntRange(MinFixAttempts, MaxFixAttempts).Draw(t, "attempts")
	a.Job, a.MaxAttempts = "ceap-{{stage}}-"+genName.Draw(t, "job"), &n
}

func drawValidSpec(t *rapid.T) Spec {
	kinds := rapid.SliceOfNDistinct(rapid.SampledFrom(ActionKinds), 1, len(ActionKinds), rapid.ID[string]).Draw(t, "kinds")
	actions := make([]Action, len(kinds))
	for i, k := range kinds {
		actions[i] = drawAction(t, k)
	}
	budget := map[string]float64{}
	for _, key := range rapid.SliceOfDistinct(rapid.SampledFrom(BudgetKeys), rapid.ID[string]).Draw(t, "budgetKeys") {
		budget[key] = rapid.Float64Range(0.5, 1000).Draw(t, "budget")
	}
	if slices.Contains(kinds, "enrich") {
		budget[SpendBudgetKey] = rapid.Float64Range(0.5, 10).Draw(t, "spendCap")
	}
	s := Spec{
		Program: genProgram.Draw(t, "program"), Dataset: genName.Draw(t, "dataset"), Gaps: "gaps.sql",
		Subject:     genName.Draw(t, "subject"),
		Eligibility: Eligibility{Exclude: rapid.SliceOfN(genName, 0, 3).Draw(t, "exclude"), CooldownDays: rapid.IntRange(0, 90).Draw(t, "cooldown")},
		Actions:     actions,
		Choose:      DefaultChoose,
		Arbitration: Arbitration{Priority: rapid.IntRange(0, 100).Draw(t, "priority"), Budget: budget},
		Holdout:     rapid.Float64Range(0.01, 0.5).Draw(t, "holdout"),
		Success:     rapid.SampledFrom(SuccessMetrics).Draw(t, "success"),
	}
	if slices.Contains(kinds, "guidance") {
		s.Holdout = MaxHoldout
	}
	if s.Success == MetricOutcomeQuery {
		s.Outcome = &Outcome{SQL: "SELECT subject, true AS succeeded FROM {{dataset}}", WindowDays: rapid.IntRange(0, 90).Draw(t, "window")}
	}
	if rapid.Bool().Draw(t, "hasRank") {
		s.Rank = &Rank{
			Model: genName.Draw(t, "model"), Label: rapid.SampledFrom([]string{"", "answered"}).Draw(t, "label"),
			Features:        rapid.SampledFrom([]string{"", "features.sql"}).Draw(t, "features"),
			MinGainAtBudget: rapid.Float64Range(0, 1).Draw(t, "minGainAtBudget"), BudgetPerDay: rapid.IntRange(0, 100).Draw(t, "budgetPerDay"),
		}
	}
	return s
}

func TestValidSpecSurvivesARoundTrip(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		spec := drawValidSpec(t)
		out, err := MarshalSpec(spec)
		if err != nil {
			t.Fatal(err)
		}
		got, problems := parseSpec(out)
		if len(problems) > 0 {
			t.Fatalf("problems = %v in\n%s", problems, out)
		}
		if diff := cmp.Diff(spec, got, cmpopts.EquateEmpty()); diff != "" {
			t.Fatalf("round trip mismatch (-want +got):\n%s\n%s", diff, out)
		}
	})
}
