package pipeline

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/plain"
)

const (
	GroupPrepare = "prepare"
	GroupLearn   = "learn"
	GroupAccept  = "accept"
	GroupScore   = "score"
	GroupChoose  = "choose"
	GroupSend    = "send"
	GroupTry     = "try"

	ToneGood    = "good"
	ToneBad     = "bad"
	ToneWaiting = "waiting"
	ToneNeutral = "neutral"

	historyRuns = 6
)

// blockGroups puts each recipe block in the stage of a flow an owner reads it under.
var blockGroups = map[string]string{
	modelrecipe.BlockData: GroupPrepare, modelrecipe.BlockFeatures: GroupPrepare, modelrecipe.BlockTarget: GroupPrepare,
	modelrecipe.BlockTrain: GroupLearn, modelrecipe.BlockJudge: GroupLearn, modelrecipe.BlockAccept: GroupAccept,
	modelrecipe.BlockScore: GroupScore, modelrecipe.BlockStore: GroupScore, modelrecipe.BlockMonitor: GroupScore,
	modelrecipe.BlockFilter: GroupChoose, modelrecipe.BlockSelect: GroupChoose,
	modelrecipe.BlockArm: GroupSend, modelrecipe.BlockSend: GroupSend, modelrecipe.BlockMeasure: GroupSend,
	modelrecipe.BlockSetup: GroupTry, modelrecipe.BlockTrial: GroupTry, modelrecipe.BlockCompare: GroupTry, modelrecipe.BlockPromote: GroupAccept,
}

// reasonWords are the platform's own set-aside reasons in words; a recipe rule reads by its own expression.
var reasonWords = map[string]string{
	"ineligible": "not eligible", "cooldown": "reached recently", "opted_out": "opted out", "bad_score": "no good score",
	"trust_hold": "on a trust hold",
}

// Verdict is the one line a flow opens with: what its newest run came to, and the next step.
type Verdict struct {
	Words, Next, Tone string
}

// ModelRef is the model a recipe flow runs on, with the page that shows it.
type ModelRef struct {
	Name, Link string
}

// HistoryRun is the result of one past run of a flow, from its run record.
type HistoryRun struct {
	ID, Result, Words string
	At                time.Time
}

// Reason is how many units a step set aside for one reason, from the step's own output.
type Reason struct {
	Key, Words string
	Count      int64
}

// recordStep copies what a block's run record says onto its step: counts, cost, the reasons it set units aside and,
// for an engineer, what ran it and what it wrote. A value the record lacks stays absent.
func recordStep(s *FlowStep, block string, st modelrecipe.BlockState, run *modelrecipe.Run, rf *RecipeFlow, links stepLinks) {
	s.Group = blockGroups[block]
	if st.In > 0 || st.Out > 0 || st.Rejected > 0 {
		s.In, s.Out, s.Rejected, s.Counted = st.In, st.Out, st.Rejected, true
	}
	ran := engineOf(block, st, run, rf.Trained)
	s.CostUSD, s.CostKnown = st.CostUSD, true
	s.Reasons = reasonsOf(ran.Reasons, rf.Rules)
	if s.Engineer == nil {
		return
	}
	e := s.Engineer
	if ran.Resource != "" {
		e.Service, e.Resource, e.States = ran.Kind, ran.Resource, nil
	}
	e.Output = st.OutputKey
	e.Tables = slices.Sorted(mapValues(ran.Tables))
	e.Record = links.record(block, run.RunID)
	e.RunID = run.RunID
}

// engineOf is what ran a block of a run, by what its records say: the train block of the run whose model record names
// the backend that trained it is drawn on that backend and its job, and every other block on the function or job
// that ran it.
func engineOf(block string, st modelrecipe.BlockState, run *modelrecipe.Run, t Trained) modelrecipe.Ran {
	ran := st.RanOf()
	if block != modelrecipe.BlockTrain || run == nil || t.RunID != run.RunID || t.Backend == "" || t.Backend == ran.Kind {
		return ran
	}
	ran.Kind, ran.Resource = t.Backend, cmp.Or(t.Job, t.Backend+" training job")
	return ran
}

type stepLinks struct{ family, recipe string }

func (l stepLinks) record(block, runID string) string {
	return RecipeFlowLink(l.family, l.recipe, block) + "&run=" + runID
}

func mapValues(m map[string]string) func(func(string) bool) {
	return func(yield func(string) bool) {
		for _, v := range m {
			if !yield(v) {
				return
			}
		}
	}
}

// reasonsOf words each set-aside reason of a step, largest first.
func reasonsOf(by map[string]int64, rules map[string]string) []Reason {
	out := make([]Reason, 0, len(by))
	for k, n := range by {
		out = append(out, Reason{Key: k, Words: reasonWordsOf(k, rules), Count: n})
	}
	slices.SortFunc(out, func(a, b Reason) int {
		if a.Count != b.Count {
			return int(b.Count - a.Count)
		}
		return strings.Compare(a.Key, b.Key)
	})
	return out
}

func reasonWordsOf(key string, rules map[string]string) string {
	if w, ok := reasonWords[key]; ok {
		return w
	}
	name := strings.TrimPrefix(key, "rule:")
	if expr, ok := rules[name]; ok && name != key {
		return "break the rule " + strconv.Quote(strings.TrimPrefix(plain.Rule(expr), "where "))
	}
	return "break the rule " + strconv.Quote(strings.ReplaceAll(name, "_", " "))
}

// practiceRun is whether a run worked on a past day and sent nothing by design.
func practiceRun(run *modelrecipe.Run) bool {
	return run.Input.Mode == modelrecipe.ModePractice || run.Input.Mode == modelrecipe.ModeTrial
}

// honestTick keeps a step from reading done when what it stands for did not happen: a send is done only when a list
// left CEAP, and an accept only when a person, or the rule on an accepted version, made the model live.
func honestTick(s *FlowStep, block string, st modelrecipe.BlockState, run *modelrecipe.Run) {
	if s.State != StepDoneState {
		return
	}
	why := ""
	switch block {
	case modelrecipe.BlockSend:
		why = sendTick(st, run)
	case modelrecipe.BlockAccept:
		why = acceptTick(st, run)
	}
	if why != "" {
		s.State, s.Reason, s.Text = StepSkippedInDry, why, why
	}
}

// sendTick is why a finished send sent nothing, or "" when a list left CEAP or the record does not say.
func sendTick(st modelrecipe.BlockState, run *modelrecipe.Run) string {
	facts := st.RanOf().Facts
	switch {
	case facts["practice"] == "true" || facts["practice"] == "" && practiceRun(run):
		return "Practice: nothing sent."
	case facts["sent"] == "0" || facts["sent"] == "" && st.In > 0 && st.Out == 0:
		return "Nothing sent: no list left CEAP."
	}
	return ""
}

// acceptTick is why a finished accept made no model live, or "" when one went live.
func acceptTick(st modelrecipe.BlockState, run *modelrecipe.Run) string {
	decision := st.RanOf().Facts["decision"]
	switch {
	case decision != "":
	case run.Approval != nil || strings.Contains(st.Sentence, "is the champion now"):
		decision = "accepted"
	case strings.Contains(st.Sentence, "The check failed"):
		decision = "kept"
	}
	switch decision {
	case "accepted", "auto_promote":
		return ""
	case "kept":
		return "Not accepted: the model did not pass its check, so the live model did not change."
	}
	return "Not accepted: no person accepted a model in this run."
}

// verdictOf is the line a recipe flow opens with, read from its steps after the newest run marked them.
func verdictOf(f *Flow, run *modelrecipe.Run) *Verdict {
	lead := "Run of " + run.StartedAt.UTC().Format("2 Jan 2006")
	if practiceRun(run) {
		lead = "Practice " + strings.ToLower(lead[:1]) + lead[1:]
	}
	if v, stop := stepVerdict(f, lead); stop {
		return v
	}
	return resultVerdict(f, lead)
}

// stepVerdict is the verdict of a run that stopped at a step: failed, refused or waiting; a running run has none.
func stepVerdict(f *Flow, lead string) (*Verdict, bool) {
	for i := range f.Steps {
		s := &f.Steps[i]
		switch s.State {
		case StepFailedState:
			return &Verdict{Words: fmt.Sprintf("%s: it failed at %s.", lead, lowerFirst(s.Name)), Next: s.Next, Tone: ToneBad}, true
		case StepRefused:
			return &Verdict{Words: lead + ": CEAP refused it.", Next: "It runs again once the data holds enough examples.", Tone: ToneBad}, true
		case StepWaiting:
			return &Verdict{Words: lead + ": it waits for you.", Next: s.Needs, Tone: ToneWaiting}, true
		case StepRunningState:
			return nil, true
		}
	}
	return nil, false
}

// resultVerdict is the verdict of a finished run, from its steps' own verdicts and honest ticks.
func resultVerdict(f *Flow, lead string) *Verdict {
	lost, beat := false, false
	for i := range f.Steps {
		lost = lost || f.Steps[i].Verdict == "lost"
		beat = beat || f.Steps[i].Verdict == "beat"
	}
	send, accept := stepOf(f, modelrecipe.BlockSend), stepOf(f, modelrecipe.BlockAccept)
	unsent := send != nil && send.State != StepDoneState
	switch {
	case lost && unsent:
		return &Verdict{Words: lead + ": worse than the baseline.", Next: "Don't send yet: change the recipe and run the practice again.", Tone: ToneBad}
	case lost:
		return &Verdict{Words: lead + ": worse than the baseline.", Next: "Stop sending until a practice run beats the baseline.", Tone: ToneBad}
	case beat && unsent:
		return &Verdict{Words: lead + ": better than the baseline, nothing sent.", Next: "It is ready to run for real when you start it.", Tone: ToneGood}
	case beat:
		return &Verdict{Words: lead + ": better than the baseline.", Next: "Keep it running.", Tone: ToneGood}
	case accept != nil && accept.State != StepDoneState:
		return &Verdict{Words: lead + ": " + lowerFirst(strings.TrimSuffix(accept.Reason, ".")) + ".", Next: "The live model stays as it was.", Tone: ToneNeutral}
	case accept != nil:
		return &Verdict{Words: lead + ": the new model is live.", Tone: ToneGood}
	case measured(f) != "":
		return &Verdict{Words: lead + ": " + measured(f), Next: "Its check names no baseline, so CEAP does not call it better or worse.", Tone: ToneNeutral}
	case unsent:
		return &Verdict{Words: lead + ": done, nothing sent.", Next: "No result to compare yet.", Tone: ToneNeutral}
	}
	return &Verdict{Words: lead + ": done.", Tone: ToneNeutral}
}

// measured is the result a finished measure step states, without its lead sentence on how it measured, or "".
func measured(f *Flow) string {
	m := stepOf(f, modelrecipe.BlockMeasure)
	if m == nil || m.State != StepDoneState || m.Text == "" {
		return ""
	}
	text := m.Text
	if i := strings.Index(text, ". "); i > 0 && strings.HasPrefix(strings.ToLower(text), "practice") {
		text = text[i+2:]
	}
	return lowerFirst(text)
}

func stepOf(f *Flow, block string) *FlowStep {
	for i := range f.Steps {
		if f.Steps[i].Block == block {
			return &f.Steps[i]
		}
	}
	return nil
}

func lowerFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToLower(s[:1]) + s[1:]
}

// historyOf is the result of each recent run of a recipe flow, newest first, from the run records alone.
func historyOf(runs []modelrecipe.Run) []HistoryRun {
	out := make([]HistoryRun, 0, min(len(runs), historyRuns))
	for i := range runs[:min(len(runs), historyRuns)] {
		run := &runs[i]
		out = append(out, HistoryRun{ID: run.RunID, At: run.StartedAt, Result: recipeResult(run.State), Words: runWords(run)})
	}
	return out
}

// runWords is one run's result in a few words, from its blocks' own verdicts and counts.
func runWords(run *modelrecipe.Run) string {
	var parts []string
	if practiceRun(run) {
		parts = append(parts, "practice")
	}
	switch run.State {
	case modelrecipe.RunFailed, modelrecipe.RunExpired:
		return strings.Join(append(parts, "failed"), ", ")
	case modelrecipe.RunWaiting:
		return strings.Join(append(parts, "waits for you"), ", ")
	case modelrecipe.RunRunning:
		return strings.Join(append(parts, "running"), ", ")
	}
	if st, ok := run.Blocks[modelrecipe.BlockSelect]; ok && st.Out > 0 {
		parts = append(parts, fmt.Sprintf("picked %s", strconv.FormatInt(st.Out, 10)))
	}
	for b := range run.Blocks {
		switch run.Blocks[b].Verdict {
		case "lost":
			return strings.Join(append(parts, "worse than the baseline"), ", ")
		case "beat":
			return strings.Join(append(parts, "better than the baseline"), ", ")
		}
	}
	return strings.Join(append(parts, "done"), ", ")
}

// modelOf is the model a recipe flow's newest run used, by its version, linked to the recipe's train step that holds it.
func modelOf(family, recipeID string, run *modelrecipe.Run) *ModelRef {
	if run == nil {
		return nil
	}
	version := run.Input.ModelVersion
	if v, err := strconv.Atoi(run.Blocks[modelrecipe.BlockAccept].RanOf().Facts["model"]); err == nil && run.Flow == modelrecipe.FlowTrain {
		version = v
	}
	if version <= 0 {
		return nil
	}
	return &ModelRef{Name: fmt.Sprintf("model version %d", version), Link: RecipeFlowLink(family, recipeID, modelrecipe.BlockTrain)}
}
