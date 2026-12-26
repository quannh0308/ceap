package api

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strings"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/pipeline"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
)

var (
	bareModel     = regexp.MustCompile(`\bmodel \d+\b`)
	innerTerm     = regexp.MustCompile(`\bpractice origin\b`)
	ruleKeyAsText = regexp.MustCompile(`\bfail the rule [a-z][a-z ]*[a-z]\b`)
	nothingSent   = regexp.MustCompile(`(?i)\bnothing (was )?sent\b|\bpractice\b`)
	notAccepted   = regexp.MustCompile(`(?i)\bcheck failed\b|\bwaiting for your accept\b|\bstays model version\b`)
)

// flowViewHits are CEAP's own check that a recipe flow reads at a glance, for any family: a finished run opens with
// its verdict, names its model and its recent runs, shows its counts with a reason for every unit it set aside, ticks
// a send or an accept only when one happened, and words its triggers and lines without inner terms.
func flowViewHits(f *gen.Flow) []string {
	if !strings.HasPrefix(f.Kind, "recipe") || f.LastRun == nil || f.LastRun.Result == "running" {
		return nil
	}
	var hits []string
	add := func(format string, args ...any) {
		hits = append(hits, fmt.Sprintf(format, append([]any{f.Title}, args...)...))
	}
	if f.Verdict == nil {
		add("The flow %q finished a run but opens with no verdict, so its result is buried in a step.")
	}
	if f.Model == nil && usesModel(f) {
		add("The flow %q runs on a model but does not name it or link to it.")
	}
	if f.History == nil || len(*f.History) == 0 {
		add("The flow %q shows no run history, so a reader cannot see how its past runs went.")
	}
	counted := false
	for i := range f.Steps {
		st := &f.Steps[i]
		counted = counted || st.RowsIn != nil || st.RowsOut != nil
		hits = append(hits, stepViewHits(f.Title, st)...)
	}
	if !counted && ranAny(f) {
		add("The flow %q finished, but no step shows how many units it read and kept, so the funnel is not drawn.")
	}
	for _, t := range f.Triggers {
		if !t.Enabled && strings.HasPrefix(t.Words, "Only when") {
			add("The flow %q lists %q as a trigger that is off, which is no trigger at all.", t.Words)
		}
	}
	return hits
}

// stepViewHits are the check's hits on one step of a recipe flow.
func stepViewHits(title string, st *gen.FlowStep) []string {
	var hits []string
	line := derefText(st.Text)
	for _, re := range []*regexp.Regexp{bareModel, innerTerm, ruleKeyAsText} {
		if m := re.FindString(line); m != "" {
			hits = append(hits, fmt.Sprintf("The flow %q step %q reads %q, an inner term or a key, not words.", title, st.Name, m))
		}
	}
	if st.State != gen.FlowStepStateDone {
		return hits
	}
	switch {
	case isSendStep(st) && (nothingSent.MatchString(line) || st.RowsOut != nil && *st.RowsOut == 0):
		hits = append(hits, fmt.Sprintf("The flow %q ticks %q as done, but no list left CEAP.", title, st.Name))
	case isAcceptStep(st) && notAccepted.MatchString(line):
		hits = append(hits, fmt.Sprintf("The flow %q ticks %q as done, but no one accepted a model.", title, st.Name))
	}
	if st.Rejected != nil && *st.Rejected > 0 && (st.Reasons == nil || len(*st.Reasons) == 0) {
		hits = append(hits, fmt.Sprintf("The flow %q step %q set aside %d units with no reason.", title, st.Name, *st.Rejected))
	}
	return hits
}

// engineerViewHits are the check's hits on the engineer view of a recipe flow: each step that ran names what ran it,
// and the steps do not all show one machine name.
func engineerViewHits(f *gen.Flow) []string {
	if !strings.HasPrefix(f.Kind, "recipe") || f.LastRun == nil {
		return nil
	}
	resources := map[string]bool{}
	ran, recorded := 0, 0
	for i := range f.Steps {
		st := &f.Steps[i]
		if st.Engineer == nil || st.State == gen.FlowStepStateNotStarted {
			continue
		}
		ran++
		resources[st.Engineer.Resource] = true
		if st.Engineer.Record != nil {
			recorded++
		}
	}
	if ran > 2 && len(resources) == 1 && recorded == 0 {
		for r := range resources {
			return []string{fmt.Sprintf("The engineer view of the flow %q shows %q on every step, not what ran each step, its rows, time and record.", f.Title, r)}
		}
	}
	return nil
}

// diagramHits are CEAP's own check of the diagram object the engineer view draws, for any flow: a step that ran names
// what ran it, and every function, job or resource on the diagram comes from a step's own record.
func diagramHits(f *gen.Flow) []string {
	if !strings.HasPrefix(f.Kind, "recipe") {
		return nil
	}
	d := f.Diagram
	if d == nil {
		if f.LastRun != nil {
			return []string{fmt.Sprintf("The flow %q ran, but the engineer view has no diagram of it.", f.Title)}
		}
		return nil
	}
	var hits []string
	for i := range d.Nodes {
		n := &d.Nodes[i]
		switch {
		case n.Role == gen.FlowDiagramNodeRoleStep:
			if h := stepNodeHit(f, n); h != "" {
				hits = append(hits, h)
			}
		case !recordedNode(f, d, n):
			hits = append(hits, fmt.Sprintf("The diagram of the flow %q draws %s %q, which no step's record names.", f.Title, derefText(n.Service), n.Name))
		}
	}
	return hits
}

// trainEngineHits are the hits on train flows whose diagram draws the train step on another engine than the one the
// model record of the flow's newest run says trained it, for any recipe and any backend.
func trainEngineHits(f *gen.Flow, recipes []pipeline.RecipeFlow) []string {
	if f.Diagram == nil || f.LastRun == nil {
		return nil
	}
	for i := range recipes {
		rf := &recipes[i]
		t := rf.Trained
		if pipeline.RecipeFlowID(mr.FlowTrain, rf.ID) != f.Id || t.Backend == "" || t.RunID != f.LastRun.RunId {
			continue
		}
		for j := range f.Diagram.Nodes {
			n := &f.Diagram.Nodes[j]
			if n.Id == "step:"+mr.BlockTrain && derefText(n.Service) != t.Backend {
				return []string{fmt.Sprintf("The diagram of the flow %q draws the step %q on %s, but its newest run trained on %s.",
					f.Title, n.Name, cmp.Or(derefText(n.Service), "nothing"), t.Backend)}
			}
		}
	}
	return nil
}

// stepNodeHit is the hit on a step node that is drawn proposed though its step ran, so its record names no resource.
func stepNodeHit(f *gen.Flow, n *gen.FlowDiagramNode) string {
	if n.State != gen.FlowDiagramNodeStateProposed || derefText(n.Detail) != pipeline.DetailUnrecorded {
		return ""
	}
	return fmt.Sprintf("The step %q of the flow %q ran, but its run record names no resource that ran it.", n.Name, f.Title)
}

// recordedNode is whether a function, job or resource node comes from a record: an edge joins it to a step drawn in
// use, and a function or job is what a step's engineer line says ran it.
func recordedNode(f *gen.Flow, d *gen.FlowDiagram, n *gen.FlowDiagramNode) bool {
	inUse := map[string]bool{}
	for i := range d.Nodes {
		if d.Nodes[i].Role == gen.FlowDiagramNodeRoleStep && d.Nodes[i].State == gen.FlowDiagramNodeStateInUse {
			inUse[d.Nodes[i].Id] = true
		}
	}
	joined := slices.ContainsFunc(d.Edges, func(e gen.FlowDiagramEdge) bool {
		return e.From == n.Id && inUse[e.To] || e.To == n.Id && inUse[e.From]
	})
	if !joined || n.Role != gen.FlowDiagramNodeRoleCompute {
		return joined
	}
	return slices.ContainsFunc(f.Steps, func(st gen.FlowStep) bool { return st.Engineer != nil && st.Engineer.Resource == n.Name })
}

func usesModel(f *gen.Flow) bool {
	for i := range f.Steps {
		st := &f.Steps[i]
		if b := derefText(st.Block); b == "score" || b == "train" || st.Name == "Train the model" || strings.HasPrefix(st.Name, "Score each") {
			return true
		}
	}
	return false
}

func ranAny(f *gen.Flow) bool {
	for i := range f.Steps {
		st := &f.Steps[i]
		if st.State == gen.FlowStepStateDone {
			return true
		}
	}
	return false
}

func isSendStep(st *gen.FlowStep) bool {
	return derefText(st.Block) == "send" || st.Block == nil && st.Name == "Send the list"
}

func isAcceptStep(st *gen.FlowStep) bool {
	return derefText(st.Block) == "accept" || st.Block == nil && st.Name == "Accept it"
}
