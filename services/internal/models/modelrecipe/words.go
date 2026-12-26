package modelrecipe

import (
	"fmt"
	"strings"

	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/plain"
)

const VersionRecordWords = "how this version was made"

type BlockSentence struct {
	Block    string `json:"block"`
	Sentence string `json:"sentence"`
}

var sourceWords = map[string]string{SourceDefault: "CEAP default", SourcePrompt: "Your prompt", SourceCode: "Your code"}

func SourceWords(source string) string { return sourceWords[source] }

func Words(r Recipe) []BlockSentence {
	var out []BlockSentence
	for _, flow := range []string{FlowTrain, FlowScore} {
		for _, name := range Flows[flow] {
			if s := blockWords(r, name); s != "" {
				out = append(out, BlockSentence{Block: name, Sentence: s})
			}
		}
	}
	return out
}

func blockWords(r Recipe, name string) string {
	b, ok := r.Blocks[name]
	if _, picks := r.Blocks[BlockSelect]; name == BlockArm && picks {
		return armWords(r)
	}
	if name == BlockJudge && b.Source != SourceCode {
		return judgeWords(r, b)
	}
	if !ok {
		return ""
	}
	if b.Source == SourceCode && b.App != nil {
		return fmt.Sprintf("The %s step runs your app %s.", name, b.App.App)
	}
	switch name {
	case BlockData:
		return dataWords(r)
	case BlockTarget:
		return targetWords(r)
	case BlockTrain:
		t, _ := Settings[TrainSettings](b)
		return "It learns again " + scheduleWords(t.Schedule) + "."
	case BlockScore:
		t, _ := Settings[ScoreSettings](b)
		return "It picks again " + scheduleWords(t.Schedule) + "."
	case BlockFilter:
		return filterWords(b)
	case BlockSelect:
		return selectWords(r, b)
	case BlockSend:
		return sendWords(r, b)
	}
	return ""
}

func dataWords(r Recipe) string {
	d, _ := Settings[DataSettings](r.Block(BlockData))
	s := fmt.Sprintf("It reads %s, one row per %s.", r.Table, unitWords(r.Unit.Kind))
	switch r.Unit.Kind {
	case UnitDataset:
		s = fmt.Sprintf("It reads the whole of %s.", r.Table)
	case UnitRow:
		s = fmt.Sprintf("It reads %s and picks from its own rows.", r.Table)
	}
	if d.Population != "" {
		s += " It keeps rows " + plain.Rule(d.Population) + "."
	}
	return s
}

func targetWords(r Recipe) string {
	t, _ := Settings[TargetSettings](r.Block(BlockTarget))
	switch {
	case r.Purpose == PurposeForecast:
		return fmt.Sprintf("It forecasts %s for the next %d days.", strings.Join(t.Measures, " and "), max(t.HorizonDays, 14))
	case t.Label == LabelColumn:
		return "It learns to find rows " + plain.Rule(t.Condition) + "."
	case t.Label == LabelRepurchase:
		return fmt.Sprintf("It learns which buyers order again within %d days.", max(t.HorizonDays, 0))
	case t.PlanOutcome != nil:
		return "It learns: " + strings.ToLower(t.PlanOutcome.Label) + "."
	case r.Purpose == PurposeSegment:
		return "It groups rows that behave alike."
	}
	return "It ranks each unit by expected value."
}

// judgeWords says the bar a new model must pass when the recipe names none: a judge bar a person set reads from its
// settings instead.
func judgeWords(r Recipe, b Block) string {
	if j, _ := Settings[JudgeSettings](b); j.Bar != "" {
		return ""
	}
	switch r.Purpose {
	case PurposeClassify:
		return "A new model passes when it ranks better than the rule even at the cautious end of its measured range, its top 10% holds at least 10% more of the outcome than a random 10%, and the chances it gives match how often the outcome happened (calibration error at most 0.05)."
	case PurposeForecast:
		return "A new forecast passes when it misses by at least 10% less than repeating " + BaselineWords(r) + "."
	}
	return ""
}

func filterWords(b Block) string {
	f, _ := Settings[FilterSettings](b)
	parts := []string{}
	if f.CooldownDays > 0 {
		parts = append(parts, fmt.Sprintf("anyone reached in the last %d days", f.CooldownDays))
	}
	for _, r := range f.Rules {
		parts = append(parts, "rows that fail the rule "+strings.TrimPrefix(plain.Rule(r.Rule), "where "))
	}
	if len(parts) == 0 {
		return "It leaves out opted-out units and units with no good score."
	}
	return "It leaves out opted-out units, units with no good score, and " + strings.Join(parts, ", ") + "."
}

func selectWords(r Recipe, b Block) string {
	s, _ := Settings[SelectSettings](b)
	high, low := Direction(r)
	units := UnitPlural(r.Unit.Kind)
	switch s.Rule {
	case SelectPeak:
		return "It picks up to 10 of the busiest and the slowest zone-hours in the next 7 days, at least 2 hours apart."
	case SelectTopN:
		return fmt.Sprintf("It picks the %d %s %s.", s.N, high, units)
	case SelectTopNPerGroup:
		return fmt.Sprintf("It picks the %d %s %s in each %s.", s.N, high, units, s.Group)
	case SelectBottomN:
		return fmt.Sprintf("It picks the %d %s %s.", s.N, low, units)
	case SelectBottomNGroup:
		return fmt.Sprintf("It picks the %d %s %s in each %s.", s.N, low, units, s.Group)
	case SelectAtLeast, SelectAtMost:
		word := map[string]string{SelectAtLeast: "at least", SelectAtMost: "at most"}[s.Rule]
		return fmt.Sprintf("It picks every one of the %s scored %s %.2f.", units, word, deref(s.Threshold))
	case SelectSegmentIn:
		return "It picks the groups " + strings.Join(s.Segments, ", ") + "."
	case SelectProgram:
		return "It picks with the program's own rules."
	}
	return ""
}

// Direction says what a high and a low score mean for a recipe, from what it learns: a speed forecast's high is the
// fastest, a rides forecast's the busiest, a classify score's the most likely.
func Direction(r Recipe) (high, low string) {
	t, _ := Settings[TargetSettings](r.Block(BlockTarget))
	if r.Purpose == PurposeForecast && len(t.Measures) > 0 {
		switch t.Measures[0] {
		case "speed":
			return "fastest", "slowest"
		case "rides":
			return "busiest", "quietest"
		}
		return "highest " + t.Measures[0], "lowest " + t.Measures[0]
	}
	if r.Purpose == PurposeRank {
		return "highest value", "lowest value"
	}
	return "most likely", "least likely"
}

// UnitPlural names a recipe's units the way a count of them reads: 140 zone-hours, 500 customers.
func UnitPlural(kind string) string {
	switch kind {
	case UnitZoneHour:
		return "zone-hours"
	case UnitDataset, UnitRow:
		return "rows"
	case "":
		return "units"
	}
	return strings.ReplaceAll(kind, "_", " ") + "s"
}

// BaselineWords is the baseline a forecast is judged against, at the grain its units have: a zone-hour forecast
// repeats the same hour a week earlier, a whole-series forecast the same day a week earlier.
func BaselineWords(r Recipe) string {
	if r.Unit.Kind == UnitZoneHour {
		return "the same hour a week earlier"
	}
	return "the same day a week earlier"
}

func armWords(r Recipe) string {
	switch r.Arms.Kind {
	case ArmsPairs:
		return "Each picked zone-hour gets a held twin zone that is not sent to, so the effect can be measured."
	case ArmsProgram:
		return fmt.Sprintf("It keeps the program's arms, holding out %.0f%%.", r.Arms.Holdout*100)
	}
	return fmt.Sprintf("It holds out %.0f%% of the picks, chosen by a secret coin, to measure the effect.", r.Arms.Holdout*100)
}

func sendWords(r Recipe, b Block) string {
	s, _ := Settings[SendSettings](b)
	wait := "once this version is accepted"
	if r.Approve == ApproveEveryRun {
		wait = "after you approve each run"
	}
	switch s.Kind {
	case SendListOnly:
		return "It writes the list and sends nothing."
	case SendHandoff:
		return "It hands the list to your campaign tool " + wait + "."
	}
	what := "It sends to your route " + wait + "."
	if r.Unit.Kind == UnitZoneHour {
		what += " These are rides expected, not people reached."
	}
	return what
}

func unitWords(kind string) string {
	if kind == UnitZoneHour {
		return "zone-hour"
	}
	return kind
}

func scheduleWords(s string) string {
	switch {
	case s == "" || s == "none" || s == "manual":
		return "only when you start it"
	case s == "on_new_version":
		return "on each new version of the data"
	case strings.HasPrefix(s, "cron(") || strings.HasPrefix(s, "rate("):
		return "on its program's schedule"
	}
	return "every " + strings.TrimSpace(strings.Replace(strings.Replace(s, "weekly ", "week on ", 1), "daily ", "day at ", 1)) + " UTC"
}

func deref(f *float64) float64 {
	if f == nil {
		return 0
	}
	return *f
}
