package program

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
)

const (
	ProgramRule  = "^[a-z][a-z0-9-]{2,39}$"
	GapsFileRule = `^[a-z0-9][a-z0-9_-]{0,63}\.sql$`
	MinHoldout   = 0.01
	MaxHoldout   = 0.5
	MaxPriority  = 100
)

var (
	programPattern  = regexp.MustCompile(ProgramRule)
	gapsFilePattern = regexp.MustCompile(GapsFileRule)
	datasetPattern  = regexp.MustCompile(dataset.IDRule)
)

var kindsWithExecutor = []string{"ask", "auto_fill", "enrich", "fix", "hold", "route", "hand_off", "guidance", "price_test"}

func HasExecutor(kind string) bool { return slices.Contains(kindsWithExecutor, kind) }

func KindsWithExecutor() []string { return slices.Clone(kindsWithExecutor) }

type report struct {
	problems []Problem
	warnings []Warning
}

func (r *report) addProblem(path, format string, args ...any) {
	r.problems = append(r.problems, Problem{Path: path, Message: fmt.Sprintf(format, args...)})
}

func (r *report) addWarning(path, message string) {
	r.warnings = append(r.warnings, Warning{Path: path, Message: message})
}

func ValidateRules(b Bundle) ([]Problem, []Warning) {
	var r report
	s := b.Spec
	checkHeader(&r, s)
	checkActions(&r, s.Actions)
	checkArbitration(&r, s.Arbitration)
	checkSpendCap(&r, s)
	checkGuidanceHoldout(&r, s)
	checkSchedule(&r, s)
	checkExclude(&r, s.Eligibility.Exclude)
	checkJoins(&r, s)
	checkGapsSQL(&r, b.GapsSQL, s.Joins)
	sort.SliceStable(r.warnings, func(i, j int) bool { return r.warnings[i].Path < r.warnings[j].Path })
	return sortProblems(r.problems), r.warnings
}

func sortProblems(problems []Problem) []Problem {
	sort.SliceStable(problems, func(i, j int) bool { return problems[i].Path < problems[j].Path })
	return problems
}

func checkHeader(r *report, s Spec) {
	if !programPattern.MatchString(s.Program) {
		r.addProblem("program", "must match %s", ProgramRule)
	}
	if !datasetPattern.MatchString(s.Dataset) {
		r.addProblem("dataset", "must match %s", dataset.IDRule)
	}
	if !gapsFilePattern.MatchString(s.Gaps) {
		r.addProblem("gaps", "must name a .sql file that matches %s", GapsFileRule)
	}
	if s.Subject == "" {
		r.addProblem("subject", "is required")
	}
	if s.Eligibility.CooldownDays < 0 {
		r.addProblem("eligibility.cooldown_days", "must be 0 or more")
	}
	if !slices.Contains(ChooseRules, s.Choose) {
		r.addProblem("choose", "must be one of %s", strings.Join(ChooseRules, ", "))
	}
	if s.Holdout < MinHoldout || s.Holdout > MaxHoldout {
		r.addProblem("holdout", "must be between %g and %g", MinHoldout, MaxHoldout)
	}
	if !slices.Contains(SuccessMetrics, s.Success) {
		r.addProblem("success", "must be one of %s", strings.Join(SuccessMetrics, ", "))
	}
	if s.Rank != nil && s.Rank.Model == "" {
		r.addProblem("rank.model", "is required when rank is set")
	}
	if s.Rank != nil && !slices.Contains([]string{"", ServingBatch, ServingOnline}, s.Rank.Serving) {
		r.addProblem("rank.serving", "must be batch or online")
	}
}

func checkActions(r *report, actions []Action) {
	if len(actions) == 0 {
		r.addProblem("actions", "must list at least one action")
	}
	seen := map[[2]string]int{}
	for i := range actions {
		a := actions[i]
		path := fmt.Sprintf("actions[%d]", i)
		if first, ok := seen[[2]string{a.Kind, a.Method}]; ok {
			r.addProblem("actions", "%s repeats the kind and method of actions[%d]", path, first)
		} else {
			seen[[2]string{a.Kind, a.Method}] = i
		}
		checkAction(r, path, a)
	}
}

func checkAction(r *report, path string, a Action) {
	if !slices.Contains(ActionKinds, a.Kind) {
		r.addProblem(path+".kind", "must be one of %s", strings.Join(ActionKinds, ", "))
		return
	}
	checkShare(r, path+".cost", a.Cost)
	checkShare(r, path+".expected_response", a.ExpectedResponse)
	if a.Kind == "enrich" {
		checkEnrich(r, path, a)
	}
	if checkAppRef(r, path, &a) {
		return
	}
	if !slices.Contains(kindsWithExecutor, a.Kind) {
		r.addWarning(path+".kind", a.Kind+" has no executor yet; runs skip this action until one ships")
	}
	switch a.Kind {
	case "auto_fill":
		checkAutoFill(r, path, a)
	case "hold":
		checkHold(r, path, a)
	case "fix":
		checkFix(r, path, a)
	case "route", "guidance":
		checkGuidance(r, path, a)
	case "hand_off":
		checkHandOff(r, path, a)
	case KindPriceTest:
		r.problems = append(r.problems, CheckPriceTestAction(path, a)...)
	case "ask":
		checkAsk(r, path, a)
	}
}

func checkAutoFill(r *report, path string, a Action) {
	if !slices.Contains(AutoFillMethods, a.Method) {
		r.addProblem(path+".method", "must be one of %s", strings.Join(AutoFillMethods, ", "))
	}
	if c := a.MinConfidence; c != nil && (*c < 0 || *c > 1) {
		r.addProblem(path+".min_confidence", "must be between 0 and 1")
	}
}

func checkAsk(r *report, path string, a Action) {
	if IsPlaceAsk(a) {
		r.problems = append(r.problems, CheckPlaceAsk(path, a)...)
	}
	if a.Who == "" {
		r.addProblem(path+".who", "is required for an ask action")
	}
	if !slices.Contains(AskChannels, a.Channel) {
		r.addProblem(path+".channel", "must be one of %s", strings.Join(AskChannels, ", "))
	}
}

func checkEnrich(r *report, path string, a Action) {
	if a.AppRef() == "" {
		r.addProblem(path+".method", "must be an app method such as app:rag-enrich/grounded")
	}
	checkShare(r, path+".min_confidence", a.MinConfidence)
	if a.TopK != nil && (*a.TopK < 1 || *a.TopK > MaxTopK) {
		r.addProblem(path+".top_k", "must be from 1 to %d", MaxTopK)
	}
}

// checkGuidanceHoldout holds a guidance program to its matched pairs: one zone of each pair is held out, a 50% share.
func checkGuidanceHoldout(r *report, s Spec) {
	if slices.ContainsFunc(s.Actions, func(a Action) bool { return a.Kind == "guidance" }) && s.Holdout != MaxHoldout {
		r.addProblem("holdout", "must be 0.5 for a guidance program: one zone of each matched pair is held out")
	}
}

func checkSpendCap(r *report, s Spec) {
	if !slices.ContainsFunc(s.Actions, func(a Action) bool { return a.Kind == "enrich" }) {
		return
	}
	if v, ok := s.Arbitration.Budget[SpendBudgetKey]; !ok || v <= 0 {
		r.addProblem("arbitration.budget."+SpendBudgetKey, "is required above 0 when an enrich action calls a paid app")
	}
}

func checkHold(r *report, path string, a Action) {
	if a.MinScore == nil || !(*a.MinScore >= 0 && *a.MinScore <= 1) {
		r.addProblem(path+".min_score", "must be between 0 and 1")
	}
	if h := a.MaxHoldHours; h == nil || *h < MinHoldHours || *h > MaxHoldHours {
		r.addProblem(path+".max_hold_hours", "must be between %d and %d", MinHoldHours, MaxHoldHours)
	}
	if !slices.Contains(HoldTimeouts, a.OnTimeout) {
		r.addProblem(path+".on_timeout", "must be one of %s", strings.Join(HoldTimeouts, ", "))
	}
	if !slices.Contains(HoldErrors, a.OnError) {
		r.addProblem(path+".on_error", "must be one of %s", strings.Join(HoldErrors, ", "))
	}
}

func checkFix(r *report, path string, a Action) {
	if a.Job == "" {
		r.addProblem(path+".job", "is required for a fix action")
	}
	if n := a.MaxAttempts; n == nil || *n < MinFixAttempts || *n > MaxFixAttempts {
		r.addProblem(path+".max_attempts", "must be between %d and %d", MinFixAttempts, MaxFixAttempts)
	}
}

func checkRoute(r *report, path string, a Action) {
	if !slices.Contains(RouteModes, a.Mode) {
		r.addProblem(path+".mode", "must be one of %s", strings.Join(RouteModes, ", "))
		return
	}
	if a.Mode != "mcp" {
		return
	}
	if a.Server == "" {
		r.addProblem(path+".server", "is required when mode is mcp")
	}
	if a.Tool == "" {
		r.addProblem(path+".tool", "is required when mode is mcp")
	}
}

// checkGuidance checks a route or guidance action: a guidance action publishes its zone and hour list through a
// route, so it needs a route mode, and it names the zones and hours it targets.
func checkGuidance(r *report, path string, a Action) {
	checkRoute(r, path, a)
	if a.Kind != "guidance" {
		return
	}
	for _, k := range []string{"zones", "hours"} {
		if strings.TrimSpace(a.Arguments[k]) == "" {
			r.addProblem(path+".arguments."+k, "is required for a guidance action")
		}
	}
}

func checkShare(r *report, path string, v *float64) {
	if v != nil && !(*v >= 0 && *v <= 1) {
		r.addProblem(path, "must be between 0 and 1")
	}
}

func checkArbitration(r *report, a Arbitration) {
	if a.Priority < 0 || a.Priority > MaxPriority {
		r.addProblem("arbitration.priority", "must be between 0 and %d", MaxPriority)
	}
	for _, key := range slices.Sorted(maps.Keys(a.Budget)) {
		path := "arbitration.budget." + key
		if !slices.Contains(BudgetKeys, key) {
			r.addProblem(path, "is not a budget key; use one of %s", strings.Join(BudgetKeys, ", "))
		} else if !(a.Budget[key] > 0) {
			r.addProblem(path, "must be a positive number")
		}
	}
}
