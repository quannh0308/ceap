package api

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/access"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/understand/findings"
)

// GetFamilyNav reads every count the family's side menu shows in one call, through the guard, so each part keeps its
// own access check; a part that cannot be read has no count.
func (s *Server) GetFamilyNav(ctx context.Context, req gen.GetFamilyNavRequestObject) (gen.GetFamilyNavResponseObject, error) {
	reads := s.reads
	if reads == nil {
		reads = s
	}
	id := req.Id
	out := gen.FamilyNav{Id: id}
	var pipe *gen.Pipeline
	var flows *gen.Flows
	var proposals *gen.DataProposals
	var mu sync.Mutex
	var wg sync.WaitGroup
	part := func(name string, read func() (*string, error)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			text, err := read()
			if err != nil {
				slog.InfoContext(ctx, "nav_read_skipped", "part", name, "id", id, "error", err.Error())
				return
			}
			mu.Lock()
			defer mu.Unlock()
			setNav(&out, name, text)
		}()
	}
	part("pipeline", func() (*string, error) {
		resp, err := reads.GetPipeline(ctx, gen.GetPipelineRequestObject{Id: id})
		r, ok := resp.(gen.GetPipeline200JSONResponse)
		p := gen.Pipeline(r)
		pipe = &p
		return nil, readError(ok, err)
	})
	part("flows", func() (*string, error) {
		resp, err := reads.GetFlows(ctx, gen.GetFlowsRequestObject{Id: id})
		r, ok := resp.(gen.GetFlows200JSONResponse)
		f := gen.Flows(r)
		flows = &f
		return nil, readError(ok, err)
	})
	part("brief", func() (*string, error) {
		resp, err := reads.GetDataBrief(ctx, gen.GetDataBriefRequestObject{Id: id})
		r, ok := resp.(gen.GetDataBrief200JSONResponse)
		if failed := readError(ok, err); failed != nil || r.Mode != "brief" {
			return nil, failed
		}
		return optionalText("v" + formatCount(max(derefInt(r.Version), 1))), nil
	})
	part("proposals", func() (*string, error) {
		resp, err := reads.ListDataProposals(ctx, gen.ListDataProposalsRequestObject{Id: id})
		r, ok := resp.(gen.ListDataProposals200JSONResponse)
		p := gen.DataProposals(r)
		proposals = &p
		return countOpenProposals(p.Proposals), readError(ok, err)
	})
	part("products", func() (*string, error) {
		limit := 1
		resp, err := reads.ListDatasetProducts(ctx, gen.ListDatasetProductsRequestObject{Id: id, Params: gen.ListDatasetProductsParams{Limit: &limit}})
		r, ok := resp.(gen.ListDatasetProducts200JSONResponse)
		if failed := readError(ok, err); failed != nil || r.State != "ready" {
			return nil, failed
		}
		n := r.Total
		for _, f := range r.Filters {
			if f.Filter == "all" {
				n = f.Count
			}
		}
		return optionalText(formatCount(int(n))), nil
	})
	part("customers", func() (*string, error) {
		resp, err := reads.GetDatasetCustomers(ctx, gen.GetDatasetCustomersRequestObject{Id: id})
		r, ok := resp.(gen.GetDatasetCustomers200JSONResponse)
		if failed := readError(ok, err); failed != nil || r.State != "ready" {
			return nil, failed
		}
		return optionalText(formatCount(int(r.People))), nil
	})
	part("brain", func() (*string, error) {
		resp, err := reads.GetDataBrain(ctx, gen.GetDataBrainRequestObject{Id: id})
		r, ok := resp.(gen.GetDataBrain200JSONResponse)
		return countInUse(gen.DataBrain(r)), readError(ok, err)
	})
	wg.Wait()
	out.Pipeline = countWaiting(pipe, flows)
	if proposals != nil && proposals.Tally != nil {
		out.Actions = countTally(*proposals.Tally)
		return gen.GetFamilyNav200JSONResponse(out), nil
	}
	resp, err := reads.ListDatasetActions(ctx, gen.ListDatasetActionsRequestObject{Id: id})
	r, ok := resp.(gen.ListDatasetActions200JSONResponse)
	switch {
	case err != nil || !ok:
	case r.Tally != nil:
		out.Actions = countTally(*r.Tally)
	case proposals != nil:
		out.Actions = countListed(r.Actions, proposals.Business)
	}
	return gen.GetFamilyNav200JSONResponse(out), nil
}

// countListed is the Actions badge with no tally: what runs, else every data action and business action.
func countListed(actions []gen.SuggestedAction, business *[]gen.BusinessAction) *string {
	running := 0
	for i := range actions {
		if actions[i].State == "running" {
			running++
		}
	}
	if running > 0 {
		return optionalText(formatCount(running) + " running")
	}
	all := len(actions)
	if business != nil {
		all += len(*business)
	}
	if all == 0 {
		return nil
	}
	return optionalText(formatCount(all))
}

func setNav(out *gen.FamilyNav, name string, text *string) {
	switch name {
	case "brief":
		out.Brief = text
	case "proposals":
		out.Proposals = text
	case "products":
		out.Products = text
	case "customers":
		out.Customers = text
	case "brain":
		out.Brain = text
	}
}

func countOpenProposals(proposals []gen.GoalProposal) *string {
	n := 0
	for i := range proposals {
		if proposals[i].State == "open" {
			n++
		}
	}
	if n == 0 {
		return nil
	}
	return optionalText(formatCount(n) + " open")
}

func countInUse(b gen.DataBrain) *string {
	n := 0
	for i := range b.Models {
		m := &b.Models[i]
		if m.State == "champion" && (m.Use == nil || m.Use.State == "in_use") {
			n++
		}
	}
	if n == 0 {
		return nil
	}
	return optionalText(formatCount(n) + " in use")
}

// countTally is the Actions badge: what runs, else every action counted.
func countTally(t gen.ActionTally) *string {
	if t.Running > 0 {
		return optionalText(formatCount(t.Running) + " running")
	}
	if all := t.Accepted + t.Testing + t.Waiting + t.Person + t.Running + t.Blocked; all > 0 {
		return optionalText(formatCount(all))
	}
	return nil
}

// countWaiting names the steps that wait for a person: a live flow's step waiting for you, and a start step that
// failed, is blocked, or needs attention before it ever ran. A step that ran and only has open quality issues does not
// wait: Quality counts those.
func countWaiting(p *gen.Pipeline, flows *gen.Flows) *string {
	var names []string
	seen := map[string]bool{}
	add := func(name string, link *string) {
		key := name
		if link != nil {
			key = *link
		}
		if !seen[key] {
			seen[key] = true
			names = append(names, name)
		}
	}
	if flows != nil {
		for i := range flows.Flows {
			if f := &flows.Flows[i]; f.State == gen.FlowStateLive {
				for j := range f.Steps {
					if st := &f.Steps[j]; st.State == gen.FlowStepStateWaitingForYou {
						add(st.Name, st.Link)
					}
				}
			}
		}
	}
	if p != nil {
		for i := range p.ColdStart {
			if c := &p.ColdStart[i]; waitsForPerson(c) {
				add(c.Name, c.Link)
			}
		}
	}
	switch len(names) {
	case 0:
		return nil
	case 1:
		return optionalText("Waits: " + names[0])
	}
	return optionalText(formatCount(len(names)) + " wait: " + strings.Join(names, ", "))
}

func waitsForPerson(c *gen.StepCard) bool {
	switch c.State {
	case "failed", "blocked":
		return true
	case "attention":
		return c.Runs == nil || c.Runs.Last == nil
	}
	return false
}

// ListFinderStates reads the last state of the four finders on each listed family the caller may read, in one call.
func (s *Server) ListFinderStates(ctx context.Context, req gen.ListFinderStatesRequestObject) (gen.ListFinderStatesResponseObject, error) {
	if len(req.Params.Ids) > maxHomeReads {
		return nil, &dataset.FieldError{Field: "ids", Reason: "lists at most 80 ids"}
	}
	ids, err := access.Keep(ctx, access.ReachOf(ctx), "list_finder_states", org.Read, slices.Compact(slices.Sorted(slices.Values(req.Params.Ids))), func(id *string) access.Object {
		return access.Object{Kind: "dataset", ID: *id}
	})
	if err != nil {
		return nil, err
	}
	slots := make(chan struct{}, homeReadsInFlight)
	rows := gather(ctx, slots, "finders", &ids, func(id string) (gen.FinderStateRow, error) { return s.readFinderRow(ctx, id) })
	slices.SortFunc(rows, func(a, b gen.FinderStateRow) int { return strings.Compare(a.Id, b.Id) })
	return gen.ListFinderStates200JSONResponse{Rows: rows}, nil
}

var finderColumns = []string{findings.Forecast, findings.Segments, findings.Anomalies, findings.Changes}

func (s *Server) readFinderRow(ctx context.Context, id string) (gen.FinderStateRow, error) {
	out := gen.FinderStateRow{Id: id, Finders: []gen.FinderState{}}
	f, _, err := s.loadFamily(ctx, id)
	if err != nil {
		return out, err
	}
	out.Id = f.ID
	p, ok, err := s.storyMember(ctx, f)
	if err != nil {
		return out, err
	}
	if !ok || s.deps.Home.Blobs == nil {
		for _, finder := range finderColumns {
			out.Finders = append(out.Finders, gen.FinderState{Finder: gen.FinderName(finder), State: gen.FinderStateStateNotRun})
		}
		return out, nil
	}
	byVersion, err := s.modelRuns(ctx, p.Dataset, p.Version)
	if err != nil {
		return out, err
	}
	for _, finder := range finderColumns {
		var shown []findings.Run
		for v := p.Version; v >= 1 && v > p.Version-pageVersions; v-- {
			shown = append(shown, findings.RunsOf(byVersion[v], finder)...)
		}
		for i := range shown {
			if shown[i].State != "skipped" {
				out.Runs++
			}
		}
		out.Finders = append(out.Finders, finderState(finder, shown, findings.RunsOf(byVersion[p.Version], finder)))
	}
	return out, nil
}

// finderState is a finder's last state in words, as its model page reads: its last run, then the check of the
// newest run of the shown version.
func finderState(finder string, shown, current []findings.Run) gen.FinderState {
	out := gen.FinderState{Finder: gen.FinderName(finder), State: gen.FinderStateStateNotRun}
	var newest *findings.Run
	if len(current) > 0 {
		newest = &current[0]
	}
	if newest != nil && newest.State == "skipped" {
		out.State, out.Note = gen.FinderStateStateSkipped, optionalText(strings.TrimSpace(newest.Skip))
		return out
	}
	if len(shown) == 0 {
		return out
	}
	last := convertModelRun(finder, shown[0])
	switch last.State {
	case gen.ModelRunStateSkipped:
		out.State, out.Note = gen.FinderStateStateSkipped, last.Reason
		return out
	case gen.ModelRunStateFailed:
		out.State, out.Note = gen.FinderStateStateStopped, last.Reason
		return out
	case gen.ModelRunStateRunning:
		out.State, out.Note = gen.FinderStateStateRunning, last.Reason
		return out
	}
	if newest == nil || newest.Judge == nil {
		out.Note = last.Reason
		return out
	}
	j := newest.Judge
	out.State = gen.FinderStateStateFailedCheck
	if j.Passed {
		out.State = gen.FinderStateStatePassed
	}
	bar := "bar"
	if findings.AtMost(j.Name) {
		bar = "at most"
	}
	out.Note = optionalText(fmt.Sprintf("score %.2f, %s %.2f", j.Value, bar, j.Bar))
	return out
}
