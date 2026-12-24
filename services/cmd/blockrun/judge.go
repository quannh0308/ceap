package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
)

const (
	forecastBar     = 0.10
	segmentBar      = 0.8
	rankBar         = 0.02
	rankCalibration = 0.05
)

type bandScore struct {
	Gain         float64 `json:"gain"`
	Wape         float64 `json:"wape"`
	BaselineWape float64 `json:"baselineWape"`
	// Path is the backtest's actual, forecast and baseline totals per step, when the train step recorded them.
	Path map[string][]float64 `json:"path,omitempty"`
}

type measureScore struct {
	Bands  map[string]bandScore `json:"bands"`
	Method string               `json:"method"`
}

type measured struct {
	Kind     string                  `json:"kind"`
	Refused  string                  `json:"refused,omitempty"`
	Main     string                  `json:"main,omitempty"`
	Folds    int                     `json:"folds,omitempty"`
	Measures map[string]measureScore `json:"measures,omitempty"`
	Judge    map[string]any          `json:"judge,omitempty"`
	Rule     string                  `json:"rule,omitempty"`
	Words    string                  `json:"words,omitempty"`
	ARI      float64                 `json:"ari,omitempty"`
	Segments int                     `json:"segments,omitempty"`
	Groups   []map[string]any        `json:"groups,omitempty"`
	Rank     map[string]float64      `json:"rank,omitempty"`
	// Candidates and Winner are the judge step's numbers when a run fit candidates (kind "candidates").
	Candidates []judgedCandidate `json:"candidates,omitempty"`
	Winner     string            `json:"winner,omitempty"`
}

const measuredCandidates = "candidates"

// judgedCandidate is one candidate as the judge step judged it.
type judgedCandidate struct {
	ID       string         `json:"id"`
	Learner  string         `json:"learner"`
	Backend  string         `json:"backend"`
	Status   string         `json:"status"`
	Reason   string         `json:"reason,omitempty"`
	Measured map[string]any `json:"measured,omitempty"`
	GapLow   float64        `json:"gapLow,omitempty"`
	CostUSD  float64        `json:"costUsd,omitempty"`
}

type verdict struct {
	metrics  map[string]any
	bar      string
	passed   bool
	gapLow   float64
	sentence string
}

func measuredOf(env *runner.Envelope) (measured, error) {
	raw, err := json.Marshal(env.Data["measured"])
	if err != nil {
		return measured{}, permanent("the train output cannot be read: %v", err)
	}
	var m measured
	if err := json.Unmarshal(raw, &m); err != nil || m.Kind == "" {
		return measured{}, permanent("the train output holds no measured numbers")
	}
	return m, nil
}

func judgeMeasured(m measured, minGain float64) verdict {
	if m.Refused != "" {
		return verdict{metrics: map[string]any{}, bar: "the train step refused", sentence: "Not judged: " + m.Refused}
	}
	switch m.Kind {
	case measuredCandidates:
		return judgeCandidates(m)
	case mr.PurposeForecast:
		return judgeForecast(m)
	case mr.PurposeSegment:
		return verdict{metrics: segmentMetrics(m), bar: "ARI >= 0.8 between halves", passed: m.ARI >= segmentBar, gapLow: m.ARI - segmentBar,
			sentence: fmt.Sprintf("Groups stay the same in %.0f%% of rows.", 100*m.ARI)}
	case mr.PurposeRank:
		return judgeRank(m, minGain)
	}
	return judgeClassify(m)
}

// segmentMetrics are a segment judge's numbers, with each group's size and profile when the train step recorded them.
func segmentMetrics(m measured) map[string]any {
	out := map[string]any{"ari": m.ARI, "segments": m.Segments}
	if len(m.Groups) > 0 {
		out["groups"] = m.Groups
	}
	return out
}

func judgeForecast(m measured) verdict {
	metrics, parts := map[string]any{}, []string{}
	passed, gapLow := false, math.Inf(1)
	names := make([]string, 0, len(m.Measures))
	for name := range m.Measures {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		ms := m.Measures[name]
		ok := len(ms.Bands) > 0
		low := math.Inf(1)
		for _, b := range ms.Bands {
			ok = ok && b.Gain >= forecastBar
			low = math.Min(low, b.Gain)
		}
		metrics[name] = map[string]any{"bands": ms.Bands, "passed": ok, "method": ms.Method}
		if name == m.Main {
			passed, gapLow = ok, low-forecastBar
		}
		parts = append(parts, forecastWords(name, ms, ok))
	}
	if math.IsInf(gapLow, 1) {
		gapLow = -forecastBar
	}
	return verdict{metrics: metrics, bar: fmt.Sprintf("WAPE gain >= 0.10 in both bands, %d folds, per measure; passed = %s", m.Folds, m.Main), passed: passed, gapLow: gapLow,
		sentence: strings.Join(parts, " ")}
}

func forecastWords(name string, ms measureScore, ok bool) string {
	b, found := ms.Bands["1-7"]
	if !found {
		return ""
	}
	if !ok {
		return fmt.Sprintf("%s uses last week's pattern: the model did not beat it.", capitalize(name))
	}
	return fmt.Sprintf("Off by %.0f%% on %s a zone-hour; the same hour a week earlier is off by %.0f%%.", 100*b.Wape, name, 100*b.BaselineWape)
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func judgeRank(m measured, minGain float64) verdict {
	if minGain == 0 {
		minGain = rankBar
	}
	gain, cal := m.Rank["gainAtBudget"], m.Rank["calibration"]
	metrics := map[string]any{}
	for k, v := range m.Rank {
		metrics[k] = v
	}
	return verdict{metrics: metrics, bar: fmt.Sprintf("value at budget gain >= %.2f over the champion or rule, calibration error <= %.2f", minGain, rankCalibration),
		passed: gain >= minGain && cal <= rankCalibration, gapLow: gain - minGain,
		sentence: fmt.Sprintf("At %.0f a day it picks %.0f right; the rule picks %.0f.", m.Rank["k"], m.Rank["k"]*m.Rank["valueAtBudget"], m.Rank["k"]*m.Rank["championValue"])}
}

func judgeClassify(m measured) verdict {
	j := m.Judge
	passed, _ := j["passed"].(bool)
	rare, _ := j["rare"].(bool)
	gap, bar := number(j["auc_low"]), "AUC gap, top-10% gain >= 10%, calibration error <= 0.05"
	if rare {
		gap, bar = number(j["pr_auc_low"]), "lower bounds of PR-AUC gap and recall-at-0.5% gap > 0, calibration error <= base rate / 5, Brier skill low > 0"
	}
	return verdict{metrics: j, bar: bar, passed: passed, gapLow: gap, sentence: cmp.Or(mr.ClassifyJudgeWords(j), m.Words)}
}

func number(v any) float64 {
	f, _ := v.(float64)
	return f
}

func (d *trainDeps) runJudge(ctx context.Context, b *runner.BlockInput) (runner.Output, error) {
	m, err := measuredOf(b.Main)
	if err != nil {
		return runner.Output{}, err
	}
	j, _ := mr.Settings[mr.JudgeSettings](b.Recipe.Block(mr.BlockJudge))
	v := judgeMeasured(m, j.MinGainAtBudget)
	champion, err := d.championMetrics(ctx, b)
	if err != nil {
		return runner.Output{}, err
	}
	out := map[string]any{"metrics": v.metrics, "bar": v.bar, "passed": v.passed, "gapLow": v.gapLow, "sentence": v.sentence, "kind": m.Kind}
	if champion != nil {
		out["championMetrics"] = champion
	}
	if m.Main != "" {
		out["main"] = m.Main
	}
	return runner.Output{Data: out, Sentence: v.sentence}, nil
}

func (d *trainDeps) championMetrics(ctx context.Context, b *runner.BlockInput) (map[string]any, error) {
	side, err := b.Side("champion")
	if err != nil {
		return nil, err
	}
	live, ok := side.(mr.Live)
	if !ok || live.Champion.Version == 0 {
		return nil, nil
	}
	model, err := d.store.GetModel(ctx, b.Flow.RecipeID, live.Champion.Version)
	if errors.Is(err, mr.ErrNotFound) || model.JudgeKey == "" {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	env, err := d.readEnvelope(ctx, model.JudgeKey)
	if err != nil {
		return map[string]any{"version": model.Version, "unread": "the champion's judge output has expired or cannot be read"}, nil
	}
	metrics, _ := env.Data["metrics"].(map[string]any)
	return map[string]any{"version": model.Version, "metrics": metrics}, nil
}

// judgeCandidates reads the judge step's verdict: the winner's numbers when one passed, else why each candidate lost.
func judgeCandidates(m measured) verdict {
	metrics := map[string]any{"candidates": m.Candidates}
	why := make([]string, 0, len(m.Candidates))
	for _, c := range m.Candidates {
		if c.ID == m.Winner && m.Winner != "" {
			metrics["winner"] = c.ID
			for k, v := range c.Measured {
				metrics[k] = v
			}
			return verdict{metrics: metrics, bar: "the gate of its purpose, then a separated gap over each simpler candidate", passed: true, gapLow: c.GapLow,
				sentence: fmt.Sprintf("%s on %s won among %d candidates.", c.Learner, c.Backend, len(m.Candidates))}
		}
		why = append(why, fmt.Sprintf("%s on %s: %s", c.Learner, c.Backend, cmp.Or(c.Reason, c.Status)))
	}
	if len(why) == 0 {
		why = append(why, "no candidate ran")
	}
	return verdict{metrics: metrics, bar: "the gate of its purpose", sentence: "No candidate passed. " + strings.Join(why, "; ") + "."}
}

// runJudgeCandidates reads the judge step's candidates on Lambda, for a check that needs no Glue. Lane J builds it.
func runJudgeCandidates(_ context.Context, _ *runner.TaskInput) (map[string]any, error) {
	return nil, notBuilt("the judge step read on Lambda")
}
