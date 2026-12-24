package api

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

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
	if out, ok := s.storedNav(ctx, req.Id); ok {
		return gen.GetFamilyNav200JSONResponse(out), nil
	}
	n := &navRead{ctx: ctx, reads: reads, id: req.Id, out: gen.FamilyNav{Id: req.Id}}
	var wg sync.WaitGroup
	for name, read := range n.parts() {
		wg.Add(1)
		go func() {
			defer wg.Done()
			n.run(name, read)
		}()
	}
	wg.Wait()
	n.out.Pipeline = countWaiting(n.pipe, n.flows)
	s.recordSurfaceCheck(ctx, req.Id, "side-menu", "The side menu", badgeHits(n.pipe, n.out.Pipeline))
	n.out.Actions = n.actions()
	s.storeNav(ctx, n.out)
	return gen.GetFamilyNav200JSONResponse(n.out), nil
}

const (
	navPrefix = "NAV#"
	navKey    = "LATEST"
	// navFresh is how long the side menu's counts are read from their stored copy: they are hints, and a page reads
	// its own data in full, so a count may lag by this much and no page waits on the seven reads behind it.
	navFresh = 5 * time.Minute
)

type storedNav struct {
	At  time.Time     `json:"at"`
	Nav gen.FamilyNav `json:"nav"`
}

func (s *Server) storedNav(ctx context.Context, id string) (gen.FamilyNav, bool) {
	if s.deps.Home.Blobs == nil {
		return gen.FamilyNav{}, false
	}
	body, ok, err := s.deps.Home.Blobs.GetBlob(ctx, navPrefix+id, navKey)
	var st storedNav
	if err != nil || !ok || json.Unmarshal(body, &st) != nil || s.deps.Now().Sub(st.At) > navFresh || st.Nav.Id != id {
		return gen.FamilyNav{}, false
	}
	return st.Nav, true
}

func (s *Server) storeNav(ctx context.Context, nav gen.FamilyNav) {
	if s.deps.Home.Blobs == nil {
		return
	}
	now := s.deps.Now().UTC()
	body, err := json.Marshal(storedNav{At: now, Nav: nav})
	if err == nil {
		err = s.deps.Home.Blobs.PutBlob(ctx, navPrefix+nav.Id, navKey, body, now)
	}
	if err != nil {
		slog.WarnContext(ctx, "store the side menu counts failed", "family", nav.Id, "error", err)
	}
}

type navRead struct {
	ctx       context.Context
	reads     gen.StrictServerInterface
	id        string
	mu        sync.Mutex
	out       gen.FamilyNav
	pipe      *gen.Pipeline
	flows     *gen.Flows
	proposals *gen.DataProposals
}

func (n *navRead) run(name string, read func() (*string, error)) {
	text, err := read()
	if err != nil {
		slog.InfoContext(n.ctx, "nav_read_skipped", "part", name, "id", n.id, "error", err.Error())
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	setNav(&n.out, name, text)
}

func (n *navRead) parts() map[string]func() (*string, error) {
	return map[string]func() (*string, error){
		"pipeline": n.readPipeline, "flows": n.readFlows, "brief": n.readBrief, "proposals": n.readProposals,
		"products": n.readProducts, "customers": n.readCustomers, "brain": n.readBrain,
	}
}

func (n *navRead) readPipeline() (*string, error) {
	resp, err := n.reads.GetPipeline(n.ctx, gen.GetPipelineRequestObject{Id: n.id})
	r, ok := resp.(gen.GetPipeline200JSONResponse)
	p := gen.Pipeline(r)
	n.pipe = &p
	return nil, readError(ok, err)
}

func (n *navRead) readFlows() (*string, error) {
	resp, err := n.reads.GetFlows(n.ctx, gen.GetFlowsRequestObject{Id: n.id})
	r, ok := resp.(gen.GetFlows200JSONResponse)
	f := gen.Flows(r)
	n.flows = &f
	return nil, readError(ok, err)
}

func (n *navRead) readBrief() (*string, error) {
	resp, err := n.reads.GetDataBrief(n.ctx, gen.GetDataBriefRequestObject{Id: n.id})
	r, ok := resp.(gen.GetDataBrief200JSONResponse)
	if failed := readError(ok, err); failed != nil || r.Mode != "brief" {
		return nil, failed
	}
	return optionalText("v" + formatCount(max(derefInt(r.Version), 1))), nil
}

func (n *navRead) readProposals() (*string, error) {
	resp, err := n.reads.ListDataProposals(n.ctx, gen.ListDataProposalsRequestObject{Id: n.id})
	r, ok := resp.(gen.ListDataProposals200JSONResponse)
	p := gen.DataProposals(r)
	n.proposals = &p
	return countOpenProposals(p.Proposals), readError(ok, err)
}

func (n *navRead) readProducts() (*string, error) {
	limit := 1
	resp, err := n.reads.ListDatasetProducts(n.ctx, gen.ListDatasetProductsRequestObject{Id: n.id, Params: gen.ListDatasetProductsParams{Limit: &limit}})
	r, ok := resp.(gen.ListDatasetProducts200JSONResponse)
	if failed := readError(ok, err); failed != nil || r.State != "ready" {
		return nil, failed
	}
	total := r.Total
	for _, f := range r.Filters {
		if f.Filter == "all" {
			total = f.Count
		}
	}
	return optionalText(formatCount(int(total))), nil
}

func (n *navRead) readCustomers() (*string, error) {
	resp, err := n.reads.GetDatasetCustomers(n.ctx, gen.GetDatasetCustomersRequestObject{Id: n.id})
	r, ok := resp.(gen.GetDatasetCustomers200JSONResponse)
	if failed := readError(ok, err); failed != nil || r.State != "ready" {
		return nil, failed
	}
	return optionalText(formatCount(int(r.People))), nil
}

func (n *navRead) readBrain() (*string, error) {
	resp, err := n.reads.GetDataBrain(n.ctx, gen.GetDataBrainRequestObject{Id: n.id})
	r, ok := resp.(gen.GetDataBrain200JSONResponse)
	return countInUse(gen.DataBrain(r)), readError(ok, err)
}

// actions is the Actions badge: the proposals' tally, else the actions list's own tally or count.
func (n *navRead) actions() *string {
	if n.proposals != nil && n.proposals.Tally != nil {
		return countTally(*n.proposals.Tally)
	}
	resp, err := n.reads.ListDatasetActions(n.ctx, gen.ListDatasetActionsRequestObject{Id: n.id})
	r, ok := resp.(gen.ListDatasetActions200JSONResponse)
	switch {
	case err != nil || !ok:
	case r.Tally != nil:
		return countTally(*r.Tally)
	case n.proposals != nil:
		return countListed(r.Actions, n.proposals.Business)
	}
	return nil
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
	w := waitList{seen: map[string]bool{}}
	if flows != nil {
		for i := range flows.Flows {
			w.addFlow(&flows.Flows[i])
		}
	}
	if p != nil {
		for i := range p.ColdStart {
			if c := &p.ColdStart[i]; waitsForPerson(c) {
				w.add(c.Name, c.Link)
			}
		}
	}
	switch len(w.names) {
	case 0:
		return nil
	case 1:
		return optionalText("Needs you: " + w.names[0])
	}
	return optionalText(formatCount(len(w.names)) + " need you: " + strings.Join(w.names, ", "))
}

type waitList struct {
	names []string
	seen  map[string]bool
}

func (w *waitList) add(name string, link *string) {
	key := name
	if link != nil {
		key = *link
	}
	if !w.seen[key] {
		w.seen[key] = true
		w.names = append(w.names, name)
	}
}

func (w *waitList) addFlow(f *gen.Flow) {
	if f.State != gen.FlowStateLive {
		return
	}
	for j := range f.Steps {
		if st := &f.Steps[j]; st.State == gen.FlowStepStateWaitingForYou {
			w.add(st.Name, st.Link)
		}
	}
}

// waitsForPerson is a start step only a person can move: one that failed, or one blocked or needing attention before it
// ever ran that a person starts. A step CEAP starts itself and has not run yet waits on CEAP's own work, so the side
// menu does not read it as stuck.
func waitsForPerson(c *gen.StepCard) bool {
	switch c.State {
	case "failed":
		return true
	case "blocked", "attention":
		return (c.Runs == nil || c.Runs.Last == nil) && !startsItself(c)
	}
	return false
}

func startsItself(c *gen.StepCard) bool {
	return c.Runs != nil && c.Runs.Starts != gen.StepRunsStartsPerson && c.Runs.Starts != gen.StepRunsStartsNotRun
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
		shown := shownRuns(byVersion, finder, p.Version)
		out.Runs += countRan(shown)
		out.Finders = append(out.Finders, finderState(finder, shown, findings.RunsOf(byVersion[p.Version], finder)))
	}
	return out, nil
}

// shownRuns are a finder's runs over the versions its model page shows, newest version first.
func shownRuns(byVersion map[int][]findings.Run, finder string, version int) []findings.Run {
	var shown []findings.Run
	for v := version; v >= 1 && v > version-pageVersions; v-- {
		shown = append(shown, findings.RunsOf(byVersion[v], finder)...)
	}
	return shown
}

func countRan(runs []findings.Run) int {
	n := 0
	for i := range runs {
		if runs[i].State != "skipped" {
			n++
		}
	}
	return n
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
