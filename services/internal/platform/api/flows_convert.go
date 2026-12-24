package api

import (
	"slices"

	"github.com/quannh0308/ceap/services/internal/models/pipeline"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
)

func convertFlows(id string, fs pipeline.Flows, engineer bool) gen.Flows {
	out := gen.Flows{Id: id, MoreProposed: fs.MoreProposed, Engineer: engineer, Flows: make([]gen.Flow, 0, len(fs.Live)+len(fs.Proposed))}
	for _, list := range [][]pipeline.Flow{fs.Live, fs.Proposed} {
		for i := range list {
			out.Flows = append(out.Flows, convertFlow(&list[i]))
		}
	}
	return out
}

func convertFlow(f *pipeline.Flow) gen.Flow {
	out := gen.Flow{Id: f.ID, Kind: f.Kind, State: gen.FlowState(f.State), Title: f.Title, Drift: f.Drift, Running: f.Running, Slower: f.Slower, Test: optionalBool(f.Test), Hidden: optionalBool(f.Hidden),
		Note: optional(f.Note), Decision: optional(f.Decision), Link: optional(f.Link), Triggers: make([]gen.FlowTrigger, 0, len(f.Triggers)),
		Steps: make([]gen.FlowStep, 0, len(f.Steps))}
	for _, t := range f.Triggers {
		out.Triggers = append(out.Triggers, gen.FlowTrigger{Words: t.Words, Enabled: t.Enabled, Resource: optional(t.Resource)})
	}
	for i := range f.Steps {
		out.Steps = append(out.Steps, convertFlowStep(&f.Steps[i]))
	}
	if f.Last != nil {
		out.LastRun = convertFlowRun(f.Last)
	}
	if f.Typical != nil {
		out.Typical = &gen.FlowTypical{Seconds: f.Typical.Seconds, Runs: f.Typical.Runs, Source: gen.FlowTypicalSource(f.Typical.Source)}
	}
	if !f.Next.IsZero() {
		out.NextRun = &f.Next
	}
	if f.Cost.Known {
		out.Cost = &gen.FlowCost{PerRunUsd: f.Cost.PerRunUSD, PerMonthUsd: f.Cost.PerMonthUSD, Source: gen.FlowCostSource(f.Cost.Source), Estimate: f.Cost.Estimate}
	}
	if f.FirstSeconds > 0 {
		out.FirstSeconds = &f.FirstSeconds
	}
	convertFlowView(f, &out)
	return out
}

// convertFlowView adds a recipe flow's opening line, model and recent runs; each is absent when no run record gives it.
func convertFlowView(f *pipeline.Flow, out *gen.Flow) {
	if v := f.Verdict; v != nil {
		out.Verdict = &gen.FlowVerdict{Words: v.Words, Next: optional(v.Next), Tone: gen.FlowVerdictTone(v.Tone)}
	}
	if m := f.Model; m != nil {
		out.Model = &gen.FlowModel{Name: m.Name, Link: m.Link}
	}
	if d := f.Diagram; d != nil {
		out.Diagram = convertDiagram(d)
	}
	if len(f.History) > 0 {
		h := make([]gen.FlowHistoryRun, 0, len(f.History))
		for _, r := range f.History {
			h = append(h, gen.FlowHistoryRun{RunId: r.ID, At: r.At, Result: r.Result, Words: r.Words})
		}
		out.History = &h
	}
}

func convertDiagram(d *pipeline.Diagram) *gen.FlowDiagram {
	out := &gen.FlowDiagram{Machine: optional(d.Machine), MachineState: gen.FlowDiagramMachineState(d.MachineState),
		Nodes: make([]gen.FlowDiagramNode, 0, len(d.Nodes)), Edges: make([]gen.FlowDiagramEdge, 0, len(d.Edges))}
	for i := range d.Nodes {
		n := &d.Nodes[i]
		node := gen.FlowDiagramNode{Id: n.ID, Role: gen.FlowDiagramNodeRole(n.Role), Name: n.Name, State: gen.FlowDiagramNodeState(n.State),
			Service: optional(n.Service), Detail: optional(n.Detail)}
		if n.Role == pipeline.NodeStep {
			step := n.Step
			node.Step = &step
		}
		out.Nodes = append(out.Nodes, node)
	}
	for _, e := range d.Edges {
		out.Edges = append(out.Edges, gen.FlowDiagramEdge{From: e.From, To: e.To, Verb: gen.FlowDiagramEdgeVerb(e.Verb), Label: optional(e.Label)})
	}
	return out
}

// convertStepRecord adds what a step's run record says: its block, stage, counts, cost and set-aside reasons.
func convertStepRecord(s *pipeline.FlowStep, out *gen.FlowStep) {
	out.Block = optional(s.Block)
	if s.Group != "" {
		g := gen.FlowStepGroup(s.Group)
		out.Group = &g
	}
	if s.Counted {
		in, o, rej := s.In, s.Out, s.Rejected
		out.RowsIn, out.RowsOut, out.Rejected = &in, &o, &rej
	}
	if s.CostKnown {
		c := s.CostUSD
		out.CostUsd = &c
	}
	if len(s.Reasons) > 0 {
		rs := make([]gen.FlowReason, 0, len(s.Reasons))
		for _, r := range s.Reasons {
			rs = append(rs, gen.FlowReason{Key: r.Key, Words: r.Words, Count: r.Count})
		}
		out.Reasons = &rs
	}
}

func convertFlowRun(r *pipeline.LastRun) *gen.FlowRun {
	return &gen.FlowRun{RunId: r.ID, At: r.At, Result: r.Result, Source: gen.FlowRunSource(r.Source), Execution: optional(r.Execution),
		Seconds: someSeconds(r.Seconds), WaitedSeconds: someSeconds(r.WaitedSeconds), RunningSeconds: someSeconds(r.RunningSeconds)}
}

func convertFlowStep(s *pipeline.FlowStep) gen.FlowStep {
	out := gen.FlowStep{Name: s.Name, State: gen.FlowStepState(s.State), Needs: optional(s.Needs), Link: optional(s.Link), Reason: optional(s.Reason),
		Next: optional(s.Next), Text: optional(s.Text), TypicalSeconds: someSeconds(s.TypicalSeconds), LastSeconds: someSeconds(s.LastSeconds)}
	if s.Verdict != "" {
		v := gen.FlowStepVerdict(s.Verdict)
		out.Verdict = &v
	}
	if e := s.Engineer; e != nil {
		out.Engineer = &gen.FlowStepEngineer{Service: e.Service, Resource: e.Resource, States: append([]string{}, e.States...), Execution: optional(e.Execution),
			Output: optional(e.Output), Record: optional(e.Record), RunId: optional(e.RunID)}
		if len(e.Tables) > 0 {
			t := slices.Clone(e.Tables)
			out.Engineer.Tables = &t
		}
	}
	convertStepRecord(s, &out)
	return out
}

func someSeconds(n int64) *int64 {
	if n <= 0 {
		return nil
	}
	return &n
}

func optionalBool(b bool) *bool {
	if !b {
		return nil
	}
	return &b
}
