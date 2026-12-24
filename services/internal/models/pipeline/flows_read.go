package pipeline

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/models/brain"
	"github.com/quannh0308/ceap/services/internal/prove/pin"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

const (
	FlowLive     = "live"
	FlowProposed = "proposed"

	StepNotStarted    = "not_started"
	StepRunningState  = "running"
	StepDoneState     = "done"
	StepFailedState   = "failed"
	StepWaiting       = "waiting_for_you"
	StepSkippedInDry  = "skipped"
	StepRefused       = "refused"
	maxProposed       = 3
	typicalRuns       = 10
	minTypicalRuns    = 3
	monthWindow       = 30 * 24 * time.Hour
	parallelReads     = 8
	OutOfDate         = "This drawing is out of date"
	SourceGate        = "gate"
	SourceJobRun      = "job_run"
	SourceEstimate    = "estimate"
	SourceExecution   = "execution"
	SourceRunRecord   = "run_record"
	SourceVersionItem = "version_item"
)

// Live reads the AWS resources behind a flow. Every call is a read; none starts, stops or changes anything.
type Live interface {
	ReadSchedule(ctx context.Context, name string) (TriggerState, error)
	ReadRule(ctx context.Context, name string) (TriggerState, error)
	ReadStates(ctx context.Context, machine string) ([]string, error)
	ReadProgress(ctx context.Context, machine, execution string) (Progress, error)
	ListExecutions(ctx context.Context, machine, prefix string) ([]Execution, error)
	ListJobRuns(ctx context.Context, job string, match JobMatch) ([]JobRun, error)
	ExecutionARN(machine, name string) string
}

// TriggerState is a schedule or rule as AWS holds it now.
type TriggerState struct {
	Found, Enabled bool
	Expression     string
}

// Execution is one Step Functions execution, by name only: no input or output is read.
type Execution struct {
	ARN, Name, Status string
	Start, Stop       time.Time
}

// Progress is what the history of one execution says, read without execution data: the running and the failed state.
type Progress struct {
	Running, Failed, Error string
	Seconds                map[string]int64
}

// JobRun is one Glue job run of a family.
type JobRun struct {
	ID, Run, State, Error string
	Start, Stop           time.Time
	DPUSeconds            float64
	Mode                  string
}

// JobMatch says which family and mode a Glue job run belongs to; Mode empty keeps every mode.
type JobMatch struct {
	Family, Mode string
}

// ProgramRun is one campaign run as the run record holds it.
type ProgramRun struct {
	ID, Mode, Status, ErrorCode, ErrorMessage string
	Started, Approved, Finished               time.Time
	CostUSD                                   float64
	HasCost                                   bool
}

// ProgramFlow is a program of the family with its schedule, holdout and recent runs, newest first.
type ProgramFlow struct {
	ID, Schedule string
	// Test is whether a build made the program to test CEAP, by the same rule as a test recipe.
	Test    bool
	Holdout float64
	Joins   []string
	Runs    []ProgramRun
}

// FlowInput is what CEAP knows about a family when it draws its flows.
type FlowInput struct {
	Stage    string
	Family   home.Family
	Programs []ProgramFlow
	Versions []dataset.Dataset
	Actions  []home.Action
	StatusOn bool
	Health   []Card
	Brain    brain.State
	Learned  bool
	Accepted map[string]bool
	Engineer bool
	Now      time.Time
	// Cube is the summary cube's state on the newest version of the story member: built, building, failed, skipped,
	// or "" when it never ran; CubeReason says why it did not build.
	Cube, CubeReason string
	// Mined is whether CEAP mined facts and questions from the family.
	Mined bool
	// Scored is the newest champion score run: when, how many rows and which version.
	Scored ScoreRun
	// Finders are the newest run of each model finder on the story member's shown version, from the run records.
	Finders []FinderRun
	// Recipes are the family's model recipes with their newest runs, drawn as recipe flows.
	Recipes []RecipeFlow
}

// FinderRun is the newest run of one model finder: its name (forecast, segments, anomalies, changes or ideas), its
// state (succeeded, skipped or failed) and when it ended.
type FinderRun struct {
	Finder, State string
	At            time.Time
}

// ScoreRun is one champion score of a version.
type ScoreRun struct {
	At      time.Time
	Rows    int64
	Version int
}

// Flow is one trigger and the steps it starts, with its live state, times and cost.
type Flow struct {
	ID, Kind, State, Title string
	Triggers               []Trigger
	Last                   *LastRun
	Typical                *Typical
	Next                   time.Time
	Cost                   Cost
	Drift                  bool
	Note, Decision, Link   string
	Steps                  []FlowStep
	Running                bool
	Slower                 bool
	Test, Hidden           bool
	FirstSeconds           int64
	// Verdict, Model and History are a recipe flow's opening line, the model it runs on and its recent runs.
	Verdict *Verdict
	Model   *ModelRef
	History []HistoryRun
	// Diagram is a recipe flow's architecture from its record, for the engineer view only.
	Diagram *Diagram
}

// Trigger is one way a flow starts, in words, with the resource behind it in the engineer view.
type Trigger struct {
	Words    string
	Enabled  bool
	Resource string
}

// LastRun is the newest run of a flow.
type LastRun struct {
	ID, Result, Words, Execution, Source string
	At                                   time.Time
	Seconds, WaitedSeconds               int64
	RunningSeconds                       int64
}

// Typical is the median duration of the newest succeeded runs.
type Typical struct {
	Seconds int64
	Runs    int
	Source  string
}

// Cost is a flow's cost per run and per month.
type Cost struct {
	PerRunUSD, PerMonthUSD float64
	Source                 string
	Estimate, Known        bool
}

// FlowStep is one plain step of a flow with its state.
type FlowStep struct {
	Name, State, Needs, Link, Reason, Next, Text string
	// Verdict is how a recipe block's result compares with its baseline: beat or lost.
	Verdict                     string
	TypicalSeconds, LastSeconds int64
	Engineer                    *StepEngineer
	// Block and Group are the recipe block a step runs and the stage an owner reads it under.
	Block, Group string
	// In, Out and Rejected are the step's own counts when Counted; CostUSD is its recorded cost when CostKnown.
	In, Out, Rejected  int64
	Counted, CostKnown bool
	CostUSD            float64
	Reasons            []Reason
}

// StepEngineer holds the AWS names behind a step, for a caller with the administer right.
type StepEngineer struct {
	Service, Resource string
	States            []string
	Execution         string
	// Output, Tables, Record and RunID are what the step's run record says it wrote, and where that record is.
	Output, Record, RunID string
	Tables                []string
}

// Flows is every live flow of a family, newest activity first, then at most 3 proposed flows.
type Flows struct {
	Live, Proposed []Flow
	MoreProposed   int
}

type flowReader struct {
	ctx  context.Context
	live Live
	in   *FlowInput
	mu   sync.Mutex
	defs map[string][]string
}

// ReadFlows draws the flows of a family from its records and live AWS reads. It stores no drawn copy.
func ReadFlows(ctx context.Context, live Live, in *FlowInput) Flows {
	r := &flowReader{ctx: ctx, live: live, in: in, defs: map[string][]string{}}
	readers := r.liveReaders()
	out := make([]*Flow, len(readers))
	sem := make(chan struct{}, parallelReads)
	var wg sync.WaitGroup
	for i, read := range readers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			out[i] = read()
		}()
	}
	wg.Wait()
	var flows Flows
	for _, f := range out {
		if f != nil {
			r.checkDrift(f)
			flows.Live = append(flows.Live, *f)
		}
	}
	slices.SortStableFunc(flows.Live, func(a, b Flow) int { return compareActivity(b, a) })
	flows.Proposed, flows.MoreProposed = r.proposedFlows()
	return flows
}

func compareActivity(a, b Flow) int {
	return cmp.Compare(lastAt(a).Unix(), lastAt(b).Unix())
}

func lastAt(f Flow) time.Time {
	if f.Last == nil {
		return time.Time{}
	}
	return f.Last.At
}

func (r *flowReader) liveReaders() []func() *Flow {
	out := []func() *Flow{r.newData, r.understand, r.healthCheck, r.relearn, r.firstModel, r.statusColumns, r.trainScore, r.logRuns, r.imports, r.recheck}
	for i := range r.in.Programs {
		p := &r.in.Programs[i]
		out = append(out, func() *Flow { return r.campaign(p) })
	}
	for i := range r.in.Recipes {
		for _, flow := range recipeFlowOrder {
			rf := &r.in.Recipes[i]
			out = append(out, func() *Flow { return r.recipeFlowOf(rf, flow) })
		}
	}
	for i := range r.in.Actions {
		if a := &r.in.Actions[i]; a.Kind == home.KindDataRequest && a.State != home.StateSuggested {
			out = append(out, func() *Flow { return r.dataRequest(a) })
		}
	}
	return out
}

// newFlow starts a flow from its template, with its triggers and steps not started.
func (r *flowReader) newFlow(kind, id string) *Flow {
	t, _ := TemplateOf(kind)
	f := &Flow{ID: id, Kind: kind, State: FlowLive, Title: t.Title}
	for _, tr := range t.Triggers {
		f.Triggers = append(f.Triggers, Trigger{Words: tr.Words, Enabled: true, Resource: r.resourceOf(tr.Bind)})
	}
	for _, s := range t.Steps {
		step := FlowStep{Name: s.Name, State: StepNotStarted}
		if r.in.Engineer && len(s.Binds) > 0 {
			b := s.Binds[0]
			step.Engineer = &StepEngineer{Service: b.Kind, Resource: r.fullName(b), States: b.States}
		}
		f.Steps = append(f.Steps, step)
	}
	return f
}

func (r *flowReader) fullName(b Bind) string {
	if b.Kind == BindRunStatus {
		return "run record status " + b.Name
	}
	return "ceap-" + r.in.Stage + "-" + b.Name
}

func (r *flowReader) resourceOf(b *Bind) string {
	if b == nil || !r.in.Engineer {
		return ""
	}
	return r.fullName(*b)
}

// readTrigger reads a rule or schedule and says whether it is on.
func (r *flowReader) readTrigger(f *Flow, i int, b Bind) TriggerState {
	name := r.fullName(b)
	var st TriggerState
	var err error
	if b.Kind == BindSchedule {
		st, err = r.live.ReadSchedule(r.ctx, name)
	} else {
		st, err = r.live.ReadRule(r.ctx, name)
	}
	if err != nil {
		slog.WarnContext(r.ctx, "read trigger failed", "name", name, "error", err)
		return st
	}
	if i < len(f.Triggers) {
		f.Triggers[i].Enabled = st.Found && st.Enabled
	}
	return st
}

// machineStates reads a machine definition once per read.
func (r *flowReader) machineStates(machine string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if states, ok := r.defs[machine]; ok {
		return states
	}
	states, err := r.live.ReadStates(r.ctx, "ceap-"+r.in.Stage+"-"+machine)
	if err != nil {
		slog.WarnContext(r.ctx, "read machine failed", "machine", machine, "error", err)
	}
	r.defs[machine] = states
	return states
}

// checkDrift marks a flow out of date when a bound state is missing from the live definition.
func (r *flowReader) checkDrift(f *Flow) {
	t, _ := TemplateOf(f.Kind)
	for _, s := range t.Steps {
		for _, b := range s.Binds {
			if b.Kind == BindSFN && r.missesStates(b) {
				f.Drift, f.Note = true, OutOfDate
			}
		}
	}
}

func (r *flowReader) missesStates(b Bind) bool {
	states := r.machineStates(b.Name)
	missing := false
	for _, st := range b.States {
		if len(states) > 0 && !slices.Contains(states, st) {
			slog.WarnContext(r.ctx, "bound state missing", "machine", b.Name, "state", st)
			missing = true
		}
	}
	return missing
}

func (r *flowReader) jobRuns(job, mode string) []JobRun {
	runs, err := r.live.ListJobRuns(r.ctx, "ceap-"+r.in.Stage+"-"+job, JobMatch{Family: r.in.Family.ID, Mode: mode})
	if err != nil {
		slog.WarnContext(r.ctx, "read job runs failed", "job", job, "error", err)
	}
	return runs
}

func (r *flowReader) executions(machine string) []Execution {
	runs, err := r.live.ListExecutions(r.ctx, "ceap-"+r.in.Stage+"-"+machine, r.in.Family.ID)
	if err != nil {
		slog.WarnContext(r.ctx, "list executions failed", "machine", machine, "error", err)
	}
	return runs
}

func (r *flowReader) progress(machine, execution string) Progress {
	p, err := r.live.ReadProgress(r.ctx, "ceap-"+r.in.Stage+"-"+machine, execution)
	if err != nil {
		slog.WarnContext(r.ctx, "read progress failed", "execution", execution, "error", err)
	}
	return p
}

func (r *flowReader) engineerExecution(arn string) string {
	if !r.in.Engineer {
		return ""
	}
	return arn
}

func holdoutWords(share float64) string {
	return fmt.Sprintf("%d%%", int(share*100+0.5))
}

func stepNamed(f *Flow, name string) *FlowStep {
	for i := range f.Steps {
		if strings.EqualFold(f.Steps[i].Name, name) {
			return &f.Steps[i]
		}
	}
	return nil
}

func markAll(f *Flow, state string) {
	for i := range f.Steps {
		f.Steps[i].State = state
	}
}

type noPins struct{}

func (noPins) Job(context.Context, string, string, string, string, []pin.Read, map[string]string, float64) (pin.Pin, error) {
	return pin.Pin{}, nil
}

func (noPins) Derived(context.Context, string, string, []string, float64) (pin.Pin, error) {
	return pin.Pin{}, nil
}

// HealthCards reads the 5 loop 2 cards with no pins, for the health check and relearn flows.
func HealthCards(ctx context.Context, in *Input) []Card {
	r := &reader{ctx: ctx, p: noPins{}, in: in}
	prod := []func(Step) Card{r.monitor, r.shadow, r.gaps, r.remedy, r.gate}
	out := make([]Card, 0, len(prod))
	for i, s := range StepsOf(LoopProduction) {
		out = append(out, prod[i](s))
	}
	return out
}
