package pipeline

import (
	"slices"

	"github.com/quannh0308/ceap/services/internal/understand/home"
)

const kindGuidance = "guidance"

var proposedKinds = map[string]string{
	home.KindCampaign:    FlowCampaign,
	home.KindStatus:      FlowStatusColumns,
	home.KindDataRequest: FlowDataRequest,
	home.KindProgram:     FlowInstallApp,
	kindGuidance:         FlowCampaign,
}

var decisions = map[string]string{
	FlowCampaign:      "Turn on in Actions",
	FlowStatusColumns: "Turn on in Actions",
	FlowDataRequest:   "Accept in Proposals",
	FlowInstallApp:    "Install in Apps",
}

// proposedFlows draws each suggested action once, by action id and rank: at most 3, and how many more there are.
func (r *flowReader) proposedFlows() (flows []Flow, more int) {
	seen := map[string]bool{}
	var actions []home.Action
	for i := range r.in.Actions {
		a := &r.in.Actions[i]
		if a.State != home.StateSuggested || seen[a.ID] || (a.Kind == home.KindStatus && r.in.StatusOn) {
			continue
		}
		seen[a.ID] = true
		actions = append(actions, *a)
	}
	slices.SortStableFunc(actions, func(a, b home.Action) int { return a.Rank - b.Rank })
	out := make([]Flow, 0, min(maxProposed, len(actions)))
	for i := range actions[:min(maxProposed, len(actions))] {
		out = append(out, r.proposedFlow(&actions[i]))
	}
	return out, len(actions) - len(out)
}

func (r *flowReader) proposedFlow(a *home.Action) Flow {
	kind, ok := proposedKinds[a.Kind]
	if !ok {
		return Flow{ID: "proposed:" + a.ID, Kind: a.Kind, State: FlowProposed, Title: a.Title, Decision: "Turn on in Actions", Link: "actions"}
	}
	f := r.newFlow(kind, "proposed:"+a.ID)
	f.State, f.Title, f.Decision, f.Link = FlowProposed, a.Title, decisions[kind], "actions"
	if kind == FlowDataRequest {
		f.Link = "proposals"
	}
	if kind == FlowCampaign {
		f.Steps[2].Name = "Hold back " + holdoutWords(max(a.Holdout, home.MinHoldout)) + " as control"
		f.Triggers[0].Words = cadenceWords(a.Cadence)
	}
	markAll(f, StepNotStarted)
	if kind == FlowStatusColumns {
		r.estimateStatus(f)
	}
	return *f
}

func cadenceWords(cadence string) string {
	switch cadence {
	case "daily":
		return "Every day"
	case "weekly":
		return "Every week"
	}
	return "When you start it"
}

// estimateStatus sizes a proposed status columns flow from the status job's recent runs on any family.
func (r *flowReader) estimateStatus(f *Flow) {
	runs, err := r.live.ListJobRuns(r.ctx, "ceap-"+r.in.Stage+"-status", JobMatch{})
	if err != nil || len(runs) == 0 {
		return
	}
	var costs, seconds []int64
	for i := range runs {
		j := &runs[i]
		if j.State == "SUCCEEDED" && !j.Stop.IsZero() {
			costs = append(costs, int64(JobCost(j.DPUSeconds)*1e6))
			seconds = append(seconds, int64(j.Stop.Sub(j.Start).Seconds()))
		}
	}
	if len(costs) == 0 {
		return
	}
	per := float64(Median(costs)) / 1e6
	f.Cost = Cost{PerRunUSD: per, PerMonthUSD: per * 4, Source: SourceEstimate, Estimate: true, Known: true}
	f.FirstSeconds = Median(seconds)
}
