package api

import (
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
	return out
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
		out.Engineer = &gen.FlowStepEngineer{Service: e.Service, Resource: e.Resource, States: append([]string{}, e.States...), Execution: optional(e.Execution)}
	}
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
