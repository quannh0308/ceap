package pipeline

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/models/brain"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

var flowNow = time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)

type fakeLive struct {
	schedules  map[string]TriggerState
	rules      map[string]TriggerState
	states     map[string][]string
	progress   map[string]Progress
	executions map[string][]Execution
	jobs       map[string][]JobRun
	mu         sync.Mutex
	calls      []string
}

func (f *fakeLive) record(call string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, call)
}

func (f *fakeLive) ReadSchedule(_ context.Context, name string) (TriggerState, error) {
	f.record("schedule " + name)
	return f.schedules[name], nil
}

func (f *fakeLive) ReadRule(_ context.Context, name string) (TriggerState, error) {
	f.record("rule " + name)
	if name == "ceap-dev-broken" {
		return TriggerState{}, errors.New("denied")
	}
	return f.rules[name], nil
}

func (f *fakeLive) ReadStates(_ context.Context, machine string) ([]string, error) {
	return f.states[machine], nil
}

func (f *fakeLive) ReadProgress(_ context.Context, _, execution string) (Progress, error) {
	return f.progress[execution], nil
}

func (f *fakeLive) ListExecutions(_ context.Context, machine, prefix string) ([]Execution, error) {
	var out []Execution
	for _, e := range f.executions[machine] {
		if strings.HasPrefix(e.Name, prefix) {
			out = append(out, e)
		}
	}
	return out, nil
}

func (f *fakeLive) ListJobRuns(_ context.Context, job string, m JobMatch) ([]JobRun, error) {
	return f.jobs[job+"/"+m.Family], nil
}

func (f *fakeLive) ExecutionARN(machine, name string) string {
	return "arn:aws:states:REGION:ACCOUNT:execution:" + machine + ":" + name
}

func liveStates() map[string][]string {
	bound, hidden := BoundStates()
	out := map[string][]string{}
	for m := range bound {
		out["ceap-dev-"+m] = append(slices.Clone(bound[m]), hidden[m]...)
	}
	return out
}

func newFake() *fakeLive {
	return &fakeLive{
		schedules: map[string]TriggerState{"ceap-dev-program-weekly-review": {Found: true, Enabled: true, Expression: "cron(0 9 ? * MON *)"}},
		rules: map[string]TriggerState{
			"ceap-dev-upload": {Found: true, Enabled: true}, "ceap-dev-dataset-ready": {Found: true, Enabled: true},
			"ceap-dev-brain-weekly": {Found: true, Enabled: true, Expression: "cron(0 3 ? * MON *)"},
		},
		states: liveStates(), progress: map[string]Progress{}, executions: map[string][]Execution{}, jobs: map[string][]JobRun{},
	}
}

func campaignInput(runs ...ProgramRun) *FlowInput {
	return &FlowInput{Stage: "dev", Family: home.Family{ID: "shop"}, Now: flowNow,
		Programs: []ProgramFlow{{ID: "weekly-review", Schedule: "weekly(MON) 09:00", Holdout: 0.1, Runs: runs}}}
}

func near(a, b float64) bool { return a-b < 1e-9 && b-a < 1e-9 }

func findFlow(t *testing.T, fs Flows, id string) Flow {
	t.Helper()
	all := slices.Concat(fs.Live, fs.Proposed)
	if i := slices.IndexFunc(all, func(f Flow) bool { return f.ID == id }); i >= 0 {
		return all[i]
	}
	t.Fatalf("no flow %s in %+v", id, fs)
	return Flow{}
}

func stepStates(f Flow) []string {
	out := make([]string, 0, len(f.Steps))
	for i := range f.Steps {
		out = append(out, f.Steps[i].State)
	}
	return out
}

func TestACampaignThatWaitsForApprovalShowsItsFirstStepAsWaitingForYou(t *testing.T) {
	run := ProgramRun{ID: "r1", Mode: "live", Status: runAwaiting, Started: flowNow.Add(-time.Hour)}
	f := findFlow(t, ReadFlows(context.Background(), newFake(), campaignInput(run)), "campaign:weekly-review")
	if f.Steps[0].State != StepWaiting || f.Steps[0].Link != "/programs/weekly-review/runs/r1" || f.Steps[1].State != StepNotStarted {
		t.Fatalf("steps %+v", f.Steps)
	}
	if f.Steps[2].Name != "Hold back 10% as control" || f.Triggers[0].Words != "Every Monday 09:00 UTC" || !f.Triggers[0].Enabled {
		t.Fatalf("flow %+v", f)
	}
	if want := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC); !f.Next.Equal(want) {
		t.Fatalf("next %v", f.Next)
	}
}

func TestADryRunSkipsTheLimitsAndTheSend(t *testing.T) {
	run := ProgramRun{ID: "r1", Mode: "dry_run", Status: runSucceeded, Started: flowNow.Add(-time.Hour), Finished: flowNow.Add(-50 * time.Minute), CostUSD: 0.04, HasCost: true}
	f := findFlow(t, ReadFlows(context.Background(), newFake(), campaignInput(run)), "campaign:weekly-review")
	want := []string{StepDoneState, StepDoneState, StepDoneState, StepSkippedInDry, StepSkippedInDry, StepDoneState}
	if !slices.Equal(stepStates(f), want) || f.Steps[3].Text != "Skipped in a dry run" {
		t.Fatalf("states %v", stepStates(f))
	}
	if f.Last.Seconds != 600 || f.Cost.PerRunUSD != 0.04 || !f.Cost.Estimate || f.Typical != nil {
		t.Fatalf("last %+v cost %+v", f.Last, f.Cost)
	}
}

func TestARunningCampaignHighlightsTheStateItIsIn(t *testing.T) {
	live := newFake()
	live.progress[live.ExecutionARN("ceap-dev-run", "r1")] = Progress{Running: "Execute"}
	run := ProgramRun{ID: "r1", Mode: "live", Status: runRunning, Started: flowNow.Add(-2 * time.Hour), Approved: flowNow.Add(-time.Hour)}
	f := findFlow(t, ReadFlows(context.Background(), live, campaignInput(run)), "campaign:weekly-review")
	want := []string{StepDoneState, StepDoneState, StepDoneState, StepDoneState, StepRunningState, StepNotStarted}
	if !slices.Equal(stepStates(f), want) || !f.Running || f.Last.RunningSeconds != 3600 || f.Last.WaitedSeconds != 3600 {
		t.Fatalf("states %v last %+v", stepStates(f), f.Last)
	}
}

func TestAFailedCampaignStepSaysWhyInPlainWords(t *testing.T) {
	live := newFake()
	live.progress[live.ExecutionARN("ceap-dev-run", "r1")] = Progress{Failed: "GapJob", Error: "Glue.ConcurrentRunsExceededException"}
	run := ProgramRun{ID: "r1", Mode: "live", Status: runFailed, Started: flowNow.Add(-2 * time.Hour), Approved: flowNow.Add(-time.Hour)}
	f := findFlow(t, ReadFlows(context.Background(), live, campaignInput(run)), "campaign:weekly-review")
	s := f.Steps[1]
	if s.State != StepFailedState || s.Reason != "Another job of this kind was running." || s.Next != "CEAP tries again on the next run." {
		t.Fatalf("step %+v", s)
	}
	if w := WordFailure("SomethingNew"); w != genericFailure {
		t.Fatalf("fallback %+v", w)
	}
}

func TestADisabledScheduleShowsNoNextRun(t *testing.T) {
	live := newFake()
	live.schedules["ceap-dev-program-weekly-review"] = TriggerState{Found: true, Enabled: false}
	f := findFlow(t, ReadFlows(context.Background(), live, campaignInput()), "campaign:weekly-review")
	if f.Triggers[0].Enabled || !f.Next.IsZero() || f.Last != nil {
		t.Fatalf("flow %+v", f)
	}
}

func TestAMissingStateMarksTheFlowOutOfDate(t *testing.T) {
	live := newFake()
	live.states["ceap-dev-run"] = []string{"ReadRun", "GapJob"}
	f := findFlow(t, ReadFlows(context.Background(), live, campaignInput()), "campaign:weekly-review")
	if !f.Drift || f.Note != OutOfDate {
		t.Fatalf("flow %+v", f)
	}
}

func TestTheTypicalTimeIsTheMedianOfTheNewestSucceededRuns(t *testing.T) {
	cases := []struct {
		n    int
		want *Typical
	}{{0, nil}, {2, nil}, {3, &Typical{Seconds: 200, Runs: 3, Source: SourceRunRecord}}, {12, &Typical{Seconds: 550, Runs: 10, Source: SourceRunRecord}}}
	for _, c := range cases {
		var runs []ProgramRun
		for i := range c.n {
			start := flowNow.Add(-time.Duration(i+1) * 24 * time.Hour)
			runs = append(runs, ProgramRun{ID: "r", Status: runSucceeded, Started: start, Finished: start.Add(time.Duration(100*(i+1)) * time.Second)},
				ProgramRun{ID: "x", Status: runFailed, Started: start, Finished: start.Add(time.Second)})
		}
		f := findFlow(t, ReadFlows(context.Background(), newFake(), campaignInput(runs...)), "campaign:weekly-review")
		if (f.Typical == nil) != (c.want == nil) || (f.Typical != nil && *f.Typical != *c.want) {
			t.Errorf("%d runs: typical %+v, want %+v", c.n, f.Typical, c.want)
		}
	}
}

func TestARunPastTwiceItsTypicalTimeIsSlowerThanUsual(t *testing.T) {
	var runs []ProgramRun
	runs = append(runs, ProgramRun{ID: "now", Status: runRunning, Started: flowNow.Add(-30 * time.Minute)})
	for i := range 3 {
		start := flowNow.Add(-time.Duration(i+1) * 24 * time.Hour)
		runs = append(runs, ProgramRun{ID: "r", Status: runSucceeded, Started: start, Finished: start.Add(10 * time.Minute)})
	}
	f := findFlow(t, ReadFlows(context.Background(), newFake(), campaignInput(runs...)), "campaign:weekly-review")
	if !f.Slower || !f.Running || f.Cost.Estimate {
		t.Fatalf("flow %+v", f)
	}
}

func newDataInput() *FlowInput {
	at := flowNow.Add(-2 * time.Hour)
	v := func(n int, status dataset.Status) dataset.Dataset {
		start := at.Add(-time.Duration(n) * 24 * time.Hour)
		return dataset.Dataset{ID: "shop", Version: 10 - n, Status: status, CreatedAt: start, FlowStartedAt: start, Execution: "arn:exec:ingest",
			Costs: []dataset.StepCost{{Step: "ingest", Actual: 0.1, HasActual: true, StartedAt: start, EndedAt: start.Add(5 * time.Minute), RunSeconds: 300}}}
	}
	return &FlowInput{Stage: "dev", Family: home.Family{ID: "shop"}, Now: flowNow,
		Versions: []dataset.Dataset{v(0, dataset.StatusReady), v(1, dataset.StatusReady), v(2, dataset.StatusReady), v(3, dataset.StatusFailed)}}
}

func TestTheNewDataFlowReadsTimesAndCostsFromTheVersionItems(t *testing.T) {
	in := newDataInput()
	f := findFlow(t, ReadFlows(context.Background(), newFake(), in), FlowNewData)
	if f.Last.Seconds != 300 || f.Typical == nil || f.Typical.Seconds != 300 || f.Cost.PerRunUSD != 0.1 || f.Cost.Source != SourceGate {
		t.Fatalf("last %+v typical %+v cost %+v", f.Last, f.Typical, f.Cost)
	}
	if f.Last.Execution != "" || f.Steps[0].Engineer != nil {
		t.Fatalf("a caller without administer got engineer fields: %+v", f.Last)
	}
	if s := stepNamed(&f, "Score each version"); s.State != StepSkippedInDry || stepNamed(&f, "Load the new version").TypicalSeconds != 300 {
		t.Fatalf("steps %+v", f.Steps)
	}
	in.Engineer = true
	f = findFlow(t, ReadFlows(context.Background(), newFake(), in), FlowNewData)
	if f.Last.Execution != "arn:exec:ingest" || f.Steps[0].Engineer == nil || f.Steps[0].Engineer.Resource != "ceap-dev-ingest" || f.Triggers[0].Resource != "ceap-dev-upload" {
		t.Fatalf("engineer fields %+v %+v", f.Last, f.Steps[0].Engineer)
	}
}

func TestAFailedVersionFailsTheStepItStoppedIn(t *testing.T) {
	in := newDataInput()
	in.Versions[0].Status, in.Versions[0].Reason = dataset.StatusFailed, "States.Timeout"
	in.Versions[0].Costs[0].EndedAt, in.Versions[0].Costs[0].HasActual = time.Time{}, false
	f := findFlow(t, ReadFlows(context.Background(), newFake(), in), FlowNewData)
	s := stepNamed(&f, "Load the new version")
	if s.State != StepFailedState || s.Reason != "The step took too long." || f.Steps[0].State != StepDoneState {
		t.Fatalf("steps %+v", f.Steps)
	}
}

func TestProposedFlowsDrawEachActionOnceAndAtMostThree(t *testing.T) {
	in := &FlowInput{Stage: "dev", Family: home.Family{ID: "shop"}, Now: flowNow, Actions: []home.Action{
		{ID: "fill", Kind: home.KindDataRequest, State: home.StateSuggested, Title: "Fill the empty columns", Rank: 1},
		{ID: "fill", Kind: home.KindDataRequest, State: home.StateSuggested, Title: "Fill the empty columns", Rank: 1},
		{ID: "status-columns", Kind: home.KindStatus, State: home.StateSuggested, Title: "Write status columns", Rank: 2},
		{ID: "reviews", Kind: home.KindCampaign, State: home.StateSuggested, Title: "Ask for reviews", Rank: 3, Holdout: 0.2, Cadence: "weekly"},
		{ID: "check", Kind: "check", State: home.StateSuggested, Title: "Review the top rows", Rank: 4},
		{ID: "on", Kind: home.KindCampaign, State: home.StateRunning, Title: "Already on", Rank: 0},
	}}
	live := newFake()
	start := flowNow.Add(-time.Hour)
	live.jobs["ceap-dev-status/"] = []JobRun{{State: "SUCCEEDED", Start: start, Stop: start.Add(80 * time.Second), DPUSeconds: 360}}
	fs := ReadFlows(context.Background(), live, in)
	if len(fs.Proposed) != 3 || fs.MoreProposed != 1 || fs.Proposed[0].ID != "proposed:fill" {
		t.Fatalf("proposed %+v more %d", fs.Proposed, fs.MoreProposed)
	}
	if p := fs.Proposed[0]; p.State != FlowProposed || p.Decision != "Accept in Proposals" || len(p.Steps) != 3 {
		t.Fatalf("data request %+v", p)
	}
	st := fs.Proposed[1]
	if st.Decision != "Turn on in Actions" || st.Cost.Source != SourceEstimate || !near(st.Cost.PerRunUSD, 0.044) || st.FirstSeconds != 80 {
		t.Fatalf("status columns %+v", st)
	}
	if c := fs.Proposed[2]; c.Steps[2].Name != "Hold back 20% as control" || c.Triggers[0].Words != "Every week" {
		t.Fatalf("campaign %+v", c)
	}
	in.Actions = append(in.Actions[:2], in.Actions[4])
	fs = ReadFlows(context.Background(), live, in)
	if title := fs.Proposed[1]; title.Kind != "check" || len(title.Steps) != 0 {
		t.Fatalf("other kinds draw their title only: %+v", title)
	}
}

func TestStatusColumnsShowOnceLiveOrProposed(t *testing.T) {
	in := &FlowInput{Stage: "dev", Family: home.Family{ID: "shop"}, Now: flowNow, StatusOn: true,
		Actions: []home.Action{{ID: "status-columns", Kind: home.KindStatus, State: home.StateSuggested, Title: "Write status columns"}}}
	live := newFake()
	start := flowNow.Add(-time.Hour)
	live.jobs["ceap-dev-status/shop"] = []JobRun{{ID: "jr_1", State: "SUCCEEDED", Start: start, Stop: start.Add(90 * time.Second), DPUSeconds: 180}}
	fs := ReadFlows(context.Background(), live, in)
	f := findFlow(t, fs, FlowStatusColumns)
	if len(fs.Proposed) != 0 || f.Cost.Source != SourceJobRun || !near(f.Cost.PerRunUSD, 0.022) || !f.Cost.Estimate || f.Last.Seconds != 90 {
		t.Fatalf("flows %+v", fs)
	}
}

func TestTheHealthAndRelearnFlowsCarryTheModelHealthCards(t *testing.T) {
	cards := []Card{
		{State: Done, Text: "2 models checked"}, {State: NotRun, Text: "No challenger"}, {State: Done, Text: "No slice"},
		{State: Attention, Text: "1 model waits", Next: "Open its Remedies page.", Step: Step{Link: "/models/m@shop/remedy"}}, {State: Done, Text: "1 model passed"},
	}
	in := &FlowInput{Stage: "dev", Family: home.Family{ID: "shop"}, Now: flowNow, Learned: true, Health: cards}
	live := newFake()
	start := flowNow.Add(-3 * time.Hour)
	live.jobs["ceap-dev-monitor/shop"] = []JobRun{{ID: "jr_m", State: "SUCCEEDED", Start: start, Stop: start.Add(3 * time.Minute), DPUSeconds: 400}}
	live.jobs["ceap-dev-brain/shop"] = []JobRun{
		{ID: "a", Run: "learn1", Mode: "learn", State: "SUCCEEDED", Start: start, Stop: start.Add(2 * time.Minute), DPUSeconds: 100},
		{ID: "b", Run: "learn1", Mode: "learn", State: "SUCCEEDED", Start: start.Add(time.Minute), Stop: start.Add(5 * time.Minute), DPUSeconds: 200},
		{ID: "c", Run: "first1", Mode: "first", State: "FAILED", Error: "States.Timeout", Start: start, Stop: start.Add(time.Minute)},
	}
	fs := ReadFlows(context.Background(), live, in)
	h := findFlow(t, fs, FlowHealthCheck)
	if h.Steps[4].State != StepWaiting || h.Steps[4].Link != "/models/m@shop/remedy" || h.Steps[1].Text != "2 models checked" || h.Steps[2].State != StepNotStarted {
		t.Fatalf("health steps %+v", h.Steps)
	}
	rl := findFlow(t, fs, FlowRelearn)
	if rl.Last.Seconds != 300 || rl.Steps[1].Text != "1 model passed" || rl.Triggers[0].Words != "Every Monday 03:00 UTC" || rl.Next.IsZero() {
		t.Fatalf("relearn %+v", rl)
	}
	fm := findFlow(t, fs, FlowFirstModel)
	if fm.Steps[1].State != StepFailedState || fm.Steps[2].State != StepNotStarted {
		t.Fatalf("first model %+v", fm.Steps)
	}
	delete(live.jobs, "ceap-dev-monitor/shop")
	idle := findFlow(t, ReadFlows(context.Background(), live, in), FlowHealthCheck)
	for _, s := range idle.Steps {
		if s.State != StepNotStarted {
			t.Fatalf("a flow with no run shows no step done: %+v", idle.Steps)
		}
	}
}

func TestLogRunsAndChecksReadExecutionsNamedAfterTheDataset(t *testing.T) {
	live := newFake()
	start := flowNow.Add(-time.Hour)
	live.executions["ceap-dev-logrun"] = []Execution{
		{ARN: "arn:l2", Name: "shop-2", Status: "RUNNING", Start: start},
		{ARN: "arn:l1", Name: "shop-1", Status: "SUCCEEDED", Start: start.Add(-time.Hour), Stop: start.Add(-30 * time.Minute)},
		{ARN: "arn:o", Name: "other-1", Status: "SUCCEEDED", Start: start},
	}
	live.progress["arn:l2"] = Progress{Running: "RunLogs"}
	live.executions["ceap-dev-checks"] = []Execution{{ARN: "arn:c", Name: "shop-3-99", Status: "FAILED", Start: start, Stop: start.Add(time.Minute)}}
	live.progress["arn:c"] = Progress{Failed: "RunChecks", Error: "States.TaskFailed", Seconds: map[string]int64{"RunChecks": 60}}
	fs := ReadFlows(context.Background(), live, &FlowInput{Stage: "dev", Family: home.Family{ID: "shop"}, Now: flowNow})
	lr := findFlow(t, fs, FlowLogRun)
	if !slices.Equal(stepStates(lr)[:3], []string{StepDoneState, StepDoneState, StepRunningState}) || !lr.Running {
		t.Fatalf("log run %v", stepStates(lr))
	}
	ck := findFlow(t, fs, FlowRecheck)
	if ck.Steps[0].State != StepFailedState || ck.Steps[0].LastSeconds != 60 || ck.Last.Result != "failed" {
		t.Fatalf("checks %+v", ck.Steps)
	}
}

func TestAnAcceptedDataRequestWaitsForTheOwnersAnswer(t *testing.T) {
	in := &FlowInput{Stage: "dev", Family: home.Family{ID: "shop"}, Now: flowNow, Actions: []home.Action{
		{ID: "fill", Kind: home.KindDataRequest, State: home.StateRunning, Title: "Fill the empty columns", Since: flowNow.Add(-time.Hour)},
		{ID: "done", Kind: home.KindDataRequest, State: home.StateDone, Title: "Add phone"},
	}}
	fs := ReadFlows(context.Background(), newFake(), in)
	if f := findFlow(t, fs, "data_request:fill"); f.Steps[1].State != StepWaiting || f.State != FlowLive {
		t.Fatalf("running request %+v", f)
	}
	if f := findFlow(t, fs, "data_request:done"); !slices.Equal(stepStates(f), []string{StepDoneState, StepDoneState, StepDoneState}) {
		t.Fatalf("done request %+v", f)
	}
}

func TestTheFirstModelWaitsForAPersonToAcceptIt(t *testing.T) {
	live := newFake()
	start := flowNow.Add(-time.Hour)
	live.jobs["ceap-dev-brain/shop"] = []JobRun{{Run: "f", Mode: "first", State: "SUCCEEDED", Start: start, Stop: start.Add(time.Minute)}}
	in := &FlowInput{Stage: "dev", Family: home.Family{ID: "shop"}, Now: flowNow, Brain: brain.State{Models: []brain.Model{{Name: "tip"}}}}
	f := findFlow(t, ReadFlows(context.Background(), live, in), FlowFirstModel)
	if f.Steps[2].State != StepWaiting {
		t.Fatalf("accept %+v", f.Steps[2])
	}
	in.Accepted = map[string]bool{"tip": true}
	if f = findFlow(t, ReadFlows(context.Background(), live, in), FlowFirstModel); f.Steps[2].State != StepDoneState {
		t.Fatalf("accepted %+v", f.Steps[2])
	}
}

func TestTheReadOnlyCallsAreTheOnlyCallsMade(t *testing.T) {
	live := newFake()
	ReadFlows(context.Background(), live, campaignInput())
	for _, c := range live.calls {
		if !strings.HasPrefix(c, "schedule ") && !strings.HasPrefix(c, "rule ") {
			t.Fatalf("call %s", c)
		}
	}
}

func TestCronWordsAndNextRuns(t *testing.T) {
	if w := CronWords("cron(0 2 * * ? *)"); w != "Every day 02:00 UTC" {
		t.Fatal(w)
	}
	if next, ok := NextCron("cron(0 2 * * ? *)", flowNow); !ok || !next.Equal(time.Date(2026, 12, 19, 2, 0, 0, 0, time.UTC)) {
		t.Fatal(next)
	}
	if _, ok := NextCron("rate(1 hour)", flowNow); ok || CronWords("rate(1 hour)") != "" || runsPerMonth("rate(1 hour)") != 1 {
		t.Fatal("rate is not a cron form")
	}
	if ScheduleWords("daily 06:30") != "Every day 06:30 UTC" || ScheduleWords("manual") != "When you start it" || Median([]int64{1, 2, 3, 4}) != 2 {
		t.Fatal("words")
	}
}

func TestAReadyVersionShowsOnlyTheStepsThatRan(t *testing.T) {
	in := newDataInput()
	f := findFlow(t, ReadFlows(context.Background(), newFake(), in), FlowNewData)
	if s := stepNamed(&f, "Build the summary"); s.State != StepNotStarted || !strings.Contains(s.Text, "hourly check") {
		t.Fatalf("a cube that never ran reads done: %+v", s)
	}
	if s := stepNamed(&f, "Find questions to ask"); s.State != StepNotStarted {
		t.Fatalf("no mined facts reads done: %+v", s)
	}
	in.Cube, in.Mined, in.Learned = "built", true, true
	in.Scored = ScoreRun{At: flowNow.Add(-time.Hour), Rows: 525461703, Version: 2}
	f = findFlow(t, ReadFlows(context.Background(), newFake(), in), FlowNewData)
	score := stepNamed(&f, "Score each version")
	if stepNamed(&f, "Build the summary").State != StepDoneState || score.State != StepDoneState || !strings.HasPrefix(score.Text, "Scored 525,461,703 rows of version 2 on ") {
		t.Fatalf("steps %+v", f.Steps)
	}
	in.Cube, in.CubeReason = "failed", "Glue ran out of memory"
	f = findFlow(t, ReadFlows(context.Background(), newFake(), in), FlowNewData)
	if s := stepNamed(&f, "Build the summary"); s.State != StepFailedState {
		t.Fatalf("failed cube %+v", s)
	}
}

func TestTheUnderstandFlowShowsTheNewestFinderRuns(t *testing.T) {
	in := campaignInput()
	in.Finders = []FinderRun{{Finder: "forecast", State: "succeeded", At: flowNow.Add(-2 * time.Hour)}, {Finder: "segments", State: "skipped", At: flowNow.Add(-3 * time.Hour)},
		{Finder: "ideas", State: "failed", At: flowNow.Add(-time.Hour)}}
	f := findFlow(t, ReadFlows(context.Background(), newFake(), in), FlowUnderstand)
	if f.Last == nil || !f.Last.At.Equal(flowNow.Add(-time.Hour)) || f.Steps[1].State != StepDoneState || f.Steps[2].State != StepFailedState {
		t.Fatalf("understand flow %+v", f)
	}
	if fs := ReadFlows(context.Background(), newFake(), campaignInput()); slices.ContainsFunc(fs.Live, func(f Flow) bool { return f.ID == FlowUnderstand }) {
		t.Fatal("a family with no finder runs shows the flow")
	}
}
