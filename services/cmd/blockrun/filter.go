package main

import (
	"context"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/plain"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
)

const (
	ReasonIneligible = "ineligible"
	ReasonCooldown   = "cooldown"
	ReasonOptedOut   = "opted_out"
	ReasonBadScore   = "bad_score"
	ReasonTrustHold  = "trust_hold"
	rulePrefix       = "rule:"
)

func filterHandler() runner.Handler { return runner.Handler{Kind: runner.KindLambda, Run: runFilter} }

// gates are what the filter steps check a unit against, read once per run.
type gates struct {
	exclude  map[string]bool
	cooldown map[string]bool
	optedOut map[string]bool
	trust    map[string]bool
	rules    []namedRule
	person   bool
	purpose  string
}

type namedRule struct {
	name string
	expr ruleExpr
}

func runFilter(ctx context.Context, b *runner.BlockInput) (runner.Output, error) {
	if err := ensureReady(ctx); err != nil {
		return runner.Output{}, err
	}
	units, err := scoredUnits(ctx, b)
	if err != nil {
		return runner.Output{}, err
	}
	g, err := readGates(ctx, b, units)
	if err != nil {
		return runner.Output{}, err
	}
	kept, rejected, by := applyGates(units, g)
	keptKey, err := writeUnits(ctx, b, "kept", kept)
	if err != nil {
		return runner.Output{}, err
	}
	rejectKey, err := writeUnits(ctx, b, "rejects", rejected)
	if err != nil {
		return runner.Output{}, err
	}
	data := map[string]any{"kept": tableRef(lakeTable(b.Recipe.Family, "kept", b.Recipe.RecipeID), keptKey),
		"rejects": tableRef(lakeTable(b.Recipe.Family, "rejects", b.Recipe.RecipeID), rejectKey), "rejectedBy": by}
	counts := runner.Counts{In: int64(len(units)), Out: int64(len(kept)), Rejected: int64(len(rejected))}
	return runner.Output{Data: data, Counts: counts, RejectedBy: by, Sentence: filterWords(len(units), len(kept), by, mr.UnitPlural(b.Recipe.Unit.Kind), ruleTexts(b))}, nil
}

func scoredUnits(ctx context.Context, b *runner.BlockInput) ([]Unit, error) {
	v, err := b.Side("scoreTable")
	if err != nil {
		return nil, err
	}
	key, _ := v.(string)
	if key == "" {
		return nil, permanent("the run carries no store output to filter")
	}
	var env runner.Envelope
	if err := world.Lake.GetJSON(ctx, key, &env); err != nil {
		return nil, err
	}
	snap, _ := env.Data["snapshot"].(string)
	var s Snapshot
	if err := world.Lake.GetJSON(ctx, snap, &s); err != nil {
		return nil, err
	}
	return s.Units, nil
}

func readGates(ctx context.Context, b *runner.BlockInput, units []Unit) (gates, error) {
	g := gates{person: b.Recipe.IsPersonUnit(), purpose: b.Recipe.Purpose}
	f, _ := mr.Settings[mr.FilterSettings](b.Recipe.Block(mr.BlockFilter))
	for _, r := range f.Rules {
		e, err := parseRule(r.Rule)
		if err != nil {
			return g, permanent("business rule %s: %v", r.Name, err)
		}
		g.rules = append(g.rules, namedRule{r.Name, e})
	}
	for _, name := range []string{"eligibility", "optOuts", "anomalyEntities"} {
		if _, err := b.Side(name); err != nil {
			return g, err
		}
	}
	if !g.person {
		return g, nil
	}
	g.exclude = setOf(f.Exclude)
	keys := make([]string, 0, len(units))
	for i := range units {
		keys = append(keys, units[i].Key)
	}
	var err error
	if g.cooldown, err = cooledDown(ctx, b, f.CooldownDays); err != nil {
		return g, err
	}
	if g.optedOut, err = world.Send.OptOuts.FindOptedOut(ctx, mr.CompileProgram(b.Recipe).Program, keys); err != nil {
		return g, transient(err)
	}
	g.trust, err = trustHolds(ctx, b.Recipe.Family)
	return g, err
}

func setOf(keys []string) map[string]bool {
	out := make(map[string]bool, len(keys))
	for _, k := range keys {
		out[k] = true
	}
	return out
}

// cooledDown are the units this recipe sent to within the cool-down days, from its earlier delivered lists.
func cooledDown(ctx context.Context, b *runner.BlockInput, days int) (map[string]bool, error) {
	if days <= 0 {
		return map[string]bool{}, nil
	}
	sent, err := sentSince(ctx, b.Flow.RecipeID, asOf(b.Flow), days)
	return sent, transient(err)
}

func anomalySQL(family string) string {
	t := fmt.Sprintf("ds_%s__find_anomalies", family)
	return fmt.Sprintf(`SELECT DISTINCT CAST(entity_key AS varchar) FROM %q WHERE row_kind = 'entity' AND CAST(flagged AS bigint) = 1 AND entity_key IS NOT NULL `+
		`AND _dataset_version = (SELECT max(_dataset_version) FROM %q)`, t, t)
}

// trustHolds are the entities the anomaly finder flagged on the newest data version, from the personal table where a
// person family's entity rows live; a family with no anomaly run has none.
func trustHolds(ctx context.Context, family string) (map[string]bool, error) {
	rows, err := world.Lake.QueryPersonal(ctx, anomalySQL(family))
	if err != nil {
		if strings.Contains(err.Error(), "TABLE_NOT_FOUND") || strings.Contains(err.Error(), "does not exist") {
			return map[string]bool{}, nil
		}
		return nil, err
	}
	out := map[string]bool{}
	for _, r := range rows {
		if len(r) > 0 && r[0] != "" {
			out[r[0]] = true
		}
	}
	return out, nil
}

// applyGates runs the steps in order and stops at a unit's first rejection, so each rejected unit has one reason.
func applyGates(units []Unit, g gates) (kept, rejected []Unit, by map[string]int64) {
	by = map[string]int64{}
	for j := range units {
		u := units[j]
		reason := rejectReason(u, g)
		if reason == "" {
			kept = append(kept, u)
			continue
		}
		u.Reason = reason
		rejected = append(rejected, u)
		by[reason]++
	}
	return kept, rejected, by
}

func rejectReason(u Unit, g gates) string {
	switch {
	case g.person && g.exclude[u.Key]:
		return ReasonIneligible
	case g.person && g.cooldown[u.Key]:
		return ReasonCooldown
	case g.person && g.optedOut[u.Key]:
		return ReasonOptedOut
	case badScore(u, g.purpose):
		return ReasonBadScore
	case g.person && g.trust[u.Key]:
		return ReasonTrustHold
	}
	values := ruleValues(u)
	for _, r := range g.rules {
		if !r.expr(values) {
			return rulePrefix + r.name
		}
	}
	return ""
}

func badScore(u Unit, purpose string) bool {
	if math.IsNaN(u.Score) || math.IsInf(u.Score, 0) {
		return true
	}
	if purpose == mr.PurposeForecast {
		return u.Score < 0
	}
	return u.Score < 0 || u.Score > 1
}

func ruleValues(u Unit) map[string]float64 {
	out := map[string]float64{"score": u.Score}
	for k, v := range u.Values {
		out[k] = v
	}
	return out
}

// ruleTexts are the recipe's filter rules by name, so a set-aside reason reads by what its rule checks.
func ruleTexts(b *runner.BlockInput) map[string]string {
	f, _ := mr.Settings[mr.FilterSettings](b.Recipe.Block(mr.BlockFilter))
	out := map[string]string{}
	for _, r := range f.Rules {
		out[r.Name] = r.Rule
	}
	return out
}

func filterWords(in, kept int, by map[string]int64, units string, rules map[string]string) string {
	if len(by) == 0 {
		return fmt.Sprintf("Kept all %d %s.", in, units)
	}
	reasons := make([]string, 0, len(by))
	for _, k := range slices.Sorted(maps.Keys(by)) {
		if expr, ok := rules[strings.TrimPrefix(k, rulePrefix)]; ok && strings.HasPrefix(k, rulePrefix) {
			reasons = append(reasons, fmt.Sprintf("%d that break the rule %q", by[k], strings.TrimPrefix(plain.Rule(expr), "where ")))
			continue
		}
		reasons = append(reasons, fmt.Sprintf("%d %s", by[k], k))
	}
	return fmt.Sprintf("Kept %d of %d %s; set aside %s.", kept, in, units, strings.Join(reasons, ", "))
}
