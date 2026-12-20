package pipeline

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

const (
	runAwaiting  = "awaiting_approval"
	runRunning   = "running"
	runRejected  = "rejected"
	runFailed    = "failed"
	runSucceeded = "succeeded"
	runPartial   = "partially_succeeded"
	modeFirst    = "first"
	modeScore    = "score"
	weeksPerMon  = 30.0 / 7
)

var loadStepNames = map[string]string{
	"copy": "Read the new file", "ingest": "Load the new version", "profile": "Profile the columns",
	"checks": "Check the data", "anomaly": "Check the data", home.StepMining: "Find questions to ask",
}

func (r *flowReader) newData() *Flow {
	if len(r.in.Versions) == 0 {
		return nil
	}
	f := r.newFlow(FlowNewData, FlowNewData)
	r.readTrigger(f, 0, Bind{Kind: BindRule, Name: "upload"})
	loads := make([]home.LoadTime, 0, len(r.in.Versions))
	var ok []int64
	var month float64
	for i := range r.in.Versions {
		d := &r.in.Versions[i]
		lt := home.TimeLoad(*d, business.Stored{}, r.in.Now)
		loads = append(loads, lt)
		if d.Status == dataset.StatusReady && lt.WallSeconds > 0 {
			ok = append(ok, lt.WallSeconds)
		}
		if r.in.Now.Sub(d.CreatedAt) <= monthWindow {
			month += lt.CostUSD
		}
	}
	newest, lt := r.in.Versions[0], loads[0]
	start := cmp.Or(newest.FlowStartedAt, newest.CreatedAt)
	f.Last = &LastRun{ID: fmt.Sprintf("version %d", newest.Version), At: start, Result: versionResult(newest.Status), Source: SourceVersionItem,
		Execution: r.engineerExecution(newest.Execution)}
	f.Typical = TypicalOf(ok, SourceVersionItem)
	r.finishLast(f, start, start.Add(time.Duration(lt.WallSeconds)*time.Second), lt.Running)
	f.Cost = Cost{PerRunUSD: lt.CostUSD, PerMonthUSD: month, Source: SourceGate, Known: lt.Recorded}
	f.Link = "/data/" + r.in.Family.ID + "#load-times"
	r.markLoad(f, newest, lt)
	addStepTypicals(f, loads)
	return f
}

func versionResult(s dataset.Status) string {
	switch s {
	case dataset.StatusReady:
		return "succeeded"
	case dataset.StatusFailed:
		return "failed"
	}
	return StepRunningState
}

// markLoad sets each step of the new data flow from the newest version's step times and status.
func (r *flowReader) markLoad(f *Flow, d dataset.Dataset, lt home.LoadTime) {
	if d.Status == dataset.StatusReady {
		markAll(f, StepDoneState)
		r.markCube(stepNamed(f, "Build the summary"))
		if s := stepNamed(f, "Find questions to ask"); s != nil && !r.in.Mined {
			s.State, s.Text = StepNotStarted, "No facts mined from this version yet."
		}
		r.markScore(stepNamed(f, "Score each version"))
		return
	}
	reached := 0
	for k := range lt.Steps {
		st := &lt.Steps[k]
		i := slices.IndexFunc(f.Steps, func(s FlowStep) bool { return s.Name == loadStepNames[st.Step] })
		if i < 0 {
			continue
		}
		reached = max(reached, i)
		switch st.State {
		case home.StepRunning:
			f.Steps[i].State = StepRunningState
		case home.StepFailed:
			failStep(&f.Steps[i], st.Reason)
		case home.StepDone, home.StepSkipped:
			f.Steps[i].State = StepDoneState
		}
	}
	for i := range reached {
		if f.Steps[i].State == StepNotStarted {
			f.Steps[i].State = StepDoneState
		}
	}
	if d.Status == dataset.StatusFailed && !slices.ContainsFunc(f.Steps, func(s FlowStep) bool { return s.State == StepFailedState }) {
		failStep(&f.Steps[reached], d.Reason)
	}
}

// markCube sets the summary step from the cube's own state, never from the dataset's status.
func (r *flowReader) markCube(s *FlowStep) {
	if s == nil {
		return
	}
	switch r.in.Cube {
	case "built":
	case "building":
		s.State = StepRunningState
	case "failed":
		failStep(s, r.in.CubeReason)
	case "skipped":
		s.State, s.Text = StepSkippedInDry, cmp.Or(r.in.CubeReason, "This data fits no summary shape.")
	default:
		s.State, s.Text = StepNotStarted, "Did not run on this version; the hourly check builds it."
	}
}

// markScore sets the scoring step from the newest outcome score run of the family.
func (r *flowReader) markScore(s *FlowStep) {
	if s == nil {
		return
	}
	sc := r.in.Scored
	switch {
	case !sc.At.IsZero():
		s.State, s.Text = StepDoneState, fmt.Sprintf("Scored %s rows of version %d on %s UTC.", home.FormatCount(sc.Rows), sc.Version, sc.At.UTC().Format("2 Jan 15:04"))
	case r.in.Learned:
		s.State, s.Text = StepSkippedInDry, "No score run yet; the next version is scored by its champion."
	default:
		s.State, s.Text = StepSkippedInDry, "No model scores this data yet."
	}
}

// addStepTypicals gives each step of the new data flow the median of its last 10 done runs, from the version items.
func addStepTypicals(f *Flow, loads []home.LoadTime) {
	seconds := map[string][]int64{}
	for i := range loads {
		for k := range loads[i].Steps {
			st := &loads[i].Steps[k]
			name := loadStepNames[st.Step]
			if name != "" && st.State == home.StepDone && st.Seconds > 0 {
				seconds[name] = append(seconds[name], st.Seconds)
			}
		}
	}
	if len(loads) > 0 {
		addLastSeconds(f, loads[0])
	}
	for name, xs := range seconds {
		if t := TypicalOf(xs, SourceVersionItem); t != nil {
			stepNamed(f, name).TypicalSeconds = t.Seconds
		}
	}
}

func addLastSeconds(f *Flow, lt home.LoadTime) {
	for k := range lt.Steps {
		if s := stepNamed(f, loadStepNames[lt.Steps[k].Step]); s != nil {
			s.LastSeconds += lt.Steps[k].Seconds
		}
	}
}

func (r *flowReader) healthCheck() *Flow {
	if !r.in.Learned || len(r.in.Health) < 4 {
		return nil
	}
	f := r.newFlow(FlowHealthCheck, FlowHealthCheck)
	r.readTrigger(f, 0, Bind{Kind: BindRule, Name: "dataset-ready"})
	runs := groupRuns(r.jobRuns("monitor", ""))
	r.summariseJobRuns(f, runs, 4)
	if len(runs) > 0 {
		f.Steps[0].State = StepDoneState
	}
	for i := range r.in.Health[:4] {
		c, s := &r.in.Health[i], &f.Steps[i+1]
		s.Text, s.Link = c.Text, c.Link
		if len(runs) == 0 {
			continue
		}
		s.State = cardState(c.State)
		if i == 3 && c.State == Attention {
			s.State, s.Needs = StepWaiting, cmp.Or(c.Next, "A repair waits for a person.")
		}
	}
	return f
}

func cardState(s string) string {
	switch s {
	case Done, Attention:
		return StepDoneState
	case Failed:
		return StepFailedState
	}
	return StepNotStarted
}

func (r *flowReader) relearn() *Flow {
	if !r.in.Learned {
		return nil
	}
	f := r.newFlow(FlowRelearn, FlowRelearn)
	st := r.readTrigger(f, 0, Bind{Kind: BindRule, Name: "brain-weekly"})
	if words := CronWords(st.Expression); words != "" {
		f.Triggers[0].Words = words
	}
	if next, ok := NextCron(st.Expression, r.in.Now); ok && f.Triggers[0].Enabled {
		f.Next = next
	}
	runs := groupRuns(filterRuns(r.jobRuns("brain", ""), func(j *JobRun) bool { return j.Mode != modeFirst && j.Mode != modeScore }))
	r.summariseJobRuns(f, runs, weeksPerMon)
	learn, gate := &f.Steps[0], &f.Steps[1]
	learn.Link, gate.Link = "brain", "brain"
	if len(runs) > 0 {
		learn.State = stateOfJob(runs[0], learn)
	}
	if len(r.in.Health) == 5 {
		gate.Text = r.in.Health[4].Text
		if len(runs) > 0 {
			gate.State = cardState(r.in.Health[4].State)
		}
	}
	return f
}

func stateOfJob(j JobRun, s *FlowStep) string {
	switch jobResult(j.State) {
	case "succeeded":
		return StepDoneState
	case "failed":
		failStep(s, j.Error)
		return StepFailedState
	}
	return StepRunningState
}

func (r *flowReader) firstModel() *Flow {
	runs := groupRuns(filterRuns(r.jobRuns("brain", ""), func(j *JobRun) bool { return j.Mode == modeFirst }))
	if len(runs) == 0 {
		return nil
	}
	f := r.newFlow(FlowFirstModel, FlowFirstModel)
	r.summariseJobRuns(f, runs, 0)
	f.Steps[0].State = StepDoneState
	f.Steps[1].State = stateOfJob(runs[0], &f.Steps[1])
	accept := &f.Steps[2]
	accept.Link = "brain"
	switch {
	case f.Steps[1].State != StepDoneState:
	case r.anyAccepted():
		accept.State = StepDoneState
	default:
		accept.State, accept.Needs = StepWaiting, "Accept the first model in What CEAP learned."
	}
	return f
}

func (r *flowReader) anyAccepted() bool {
	for i := range r.in.Brain.Models {
		if r.in.Accepted[r.in.Brain.Models[i].Name] {
			return true
		}
	}
	return false
}

func (r *flowReader) statusColumns() *Flow {
	if !r.in.StatusOn {
		return nil
	}
	f := r.newFlow(FlowStatusColumns, FlowStatusColumns)
	runs := r.jobRuns("status", "")
	r.summariseJobRuns(f, runs, 4)
	if len(runs) > 0 {
		f.Steps[0].State = stateOfJob(runs[0], &f.Steps[0])
		if f.Steps[0].State == StepDoneState {
			f.Steps[1].State = StepDoneState
		}
	}
	return f
}

func (r *flowReader) trainScore() *Flow {
	runs := r.jobRuns("score", "")
	if len(runs) == 0 {
		return nil
	}
	f := r.newFlow(FlowTrainScore, FlowTrainScore)
	st := r.readTrigger(f, 1, Bind{Kind: BindSchedule, Name: "score-daily"})
	if next, ok := NextCron(st.Expression, r.in.Now); ok && f.Triggers[1].Enabled {
		f.Next = next
	}
	r.summariseJobRuns(f, runs, runsPerMonth(st.Expression))
	f.Steps[0].State, f.Steps[1].State = StepDoneState, StepDoneState
	f.Steps[2].State = stateOfJob(runs[0], &f.Steps[2])
	return f
}

func (r *flowReader) logRuns() *Flow {
	return r.machineFlow(FlowLogRun, MachineLogRun)
}

func (r *flowReader) imports() *Flow {
	return r.machineFlow(FlowImport, MachineImport)
}

func (r *flowReader) recheck() *Flow {
	f := r.machineFlow(FlowRecheck, MachineChecks)
	if f == nil || r.in.Now.Sub(f.Last.At) > monthWindow {
		return nil
	}
	return f
}

// machineFlow draws a flow whose runs are executions named after the dataset, with steps from the newest one's history.
func (r *flowReader) machineFlow(kind, machine string) *Flow {
	runs := r.executions(machine)
	if len(runs) == 0 {
		return nil
	}
	f := r.newFlow(kind, kind)
	r.summariseExecutions(f, runs)
	t, _ := TemplateOf(kind)
	switch runs[0].Status {
	case "SUCCEEDED":
		markAll(f, StepDoneState)
	default:
		r.markProgress(f, t, machine, r.progress(machine, runs[0].ARN))
	}
	if f.Last != nil {
		f.Cost = Cost{Source: SourceGate}
	}
	return f
}

// markProgress sets steps from an execution's history: steps before the running or failed one are done.
func (r *flowReader) markProgress(f *Flow, t Template, machine string, p Progress) {
	at := cmp.Or(p.Running, p.Failed)
	i := slices.IndexFunc(t.Steps, func(s StepTemplate) bool {
		return slices.ContainsFunc(s.Binds, func(b Bind) bool { return b.Name == machine && slices.Contains(b.States, at) })
	})
	if i < 0 {
		return
	}
	for j := range i {
		f.Steps[j].State = StepDoneState
	}
	if p.Running != "" {
		f.Steps[i].State = StepRunningState
		return
	}
	failStep(&f.Steps[i], p.Error)
	for name, s := range p.Seconds {
		if j := slices.IndexFunc(t.Steps, func(st StepTemplate) bool {
			return slices.ContainsFunc(st.Binds, func(b Bind) bool { return slices.Contains(b.States, name) })
		}); j >= 0 {
			f.Steps[j].LastSeconds += s
		}
	}
}

func (r *flowReader) dataRequest(a *home.Action) *Flow {
	f := r.newFlow(FlowDataRequest, "data_request:"+a.ID)
	f.Title = a.Title
	f.Steps[0].State = StepDoneState
	if a.State == home.StateDone {
		markAll(f, StepDoneState)
		f.Note = "Done. The work goes on in When new data lands."
		return f
	}
	wait := &f.Steps[1]
	wait.State, wait.Needs, wait.Link = StepWaiting, "The data owner answers the request.", "actions"
	f.Last = &LastRun{ID: a.ID, At: a.Since, Result: StepRunningState, Source: SourceRunRecord}
	f.Running = false
	return f
}

// filterRuns keeps the runs that match, in a new slice, so a cached list stays as it is.
func filterRuns(runs []JobRun, keep func(*JobRun) bool) []JobRun {
	var out []JobRun
	for i := range runs {
		if keep(&runs[i]) {
			out = append(out, runs[i])
		}
	}
	return out
}

// groupRuns joins the Glue runs of one workflow run, keyed by their run id, into one run from the first start to the last end.
func groupRuns(runs []JobRun) []JobRun {
	var out []JobRun
	index := map[string]int{}
	for k := range runs {
		j := &runs[k]
		key := j.Run
		i, ok := index[key]
		if key == "" || !ok {
			index[key] = len(out)
			out = append(out, *j)
			continue
		}
		g := &out[i]
		g.DPUSeconds += j.DPUSeconds
		g.Start = minTime(g.Start, j.Start)
		g.Stop = maxTime(g.Stop, j.Stop)
		if j.State != "SUCCEEDED" {
			g.State, g.Error = j.State, cmp.Or(g.Error, j.Error)
		}
	}
	return out
}

func minTime(a, b time.Time) time.Time {
	if a.IsZero() || (!b.IsZero() && b.Before(a)) {
		return b
	}
	return a
}

func (r *flowReader) campaign(p *ProgramFlow) *Flow {
	f := r.newFlow(FlowCampaign, "campaign:"+p.ID)
	f.Title = programTitle(p.ID)
	b := Bind{Kind: BindSchedule, Name: ProgramScheduleSuffix(r.in.Stage, p.ID)}
	f.Triggers[0] = Trigger{Words: ScheduleWords(p.Schedule), Enabled: false, Resource: r.resourceOf(&b)}
	if program.IsScheduled(program.Spec{Schedule: p.Schedule}) {
		r.readTrigger(f, 0, b)
		if next, ok := program.NextRun(p.Schedule, r.in.Now); ok && f.Triggers[0].Enabled {
			f.Next = next
		}
	}
	f.Steps[2].Name = strings.ReplaceAll(f.Steps[2].Name, "{holdout}", holdoutWords(p.Holdout))
	f.Steps[0].Link = "/programs/" + p.ID
	if len(p.Runs) == 0 {
		return f
	}
	r.summariseCampaign(f, p)
	r.markCampaign(f, p.ID, &p.Runs[0])
	return f
}

func programTitle(id string) string {
	words := strings.ReplaceAll(id, "-", " ")
	return strings.ToUpper(words[:1]) + words[1:]
}

// summariseCampaign reads the last run, typical time and cost of a program from its run records.
func (r *flowReader) summariseCampaign(f *Flow, p *ProgramFlow) {
	last := p.Runs[0]
	f.Last = &LastRun{ID: last.ID, At: last.Started, Result: last.Status, Source: SourceRunRecord, Execution: r.engineerExecution(r.live.ExecutionARN("ceap-"+r.in.Stage+"-"+MachineRun, last.ID))}
	var ok []int64
	var month float64
	for i := range p.Runs {
		run := &p.Runs[i]
		if (run.Status == runSucceeded || run.Status == runPartial) && !run.Finished.IsZero() {
			ok = append(ok, campaignSeconds(*run))
		}
		if r.in.Now.Sub(run.Started) <= monthWindow {
			month += run.CostUSD
		}
	}
	f.Typical = TypicalOf(ok, SourceRunRecord)
	r.finishLast(f, cmp.Or(last.Approved, last.Started), last.Finished, last.Status == runRunning)
	if !last.Approved.IsZero() {
		f.Last.WaitedSeconds = int64(last.Approved.Sub(last.Started).Seconds())
	}
	f.Cost = Cost{PerRunUSD: last.CostUSD, PerMonthUSD: month, Source: SourceGate, Known: last.HasCost}
	if len(p.Runs) < 2 {
		f.Cost.PerMonthUSD, f.Cost.Estimate = last.CostUSD*runsPerMonth(scheduleCron(p.Schedule)), true
	}
}

func scheduleCron(s string) string {
	expr, _ := program.ScheduleExpression(s)
	return expr
}

func campaignSeconds(run ProgramRun) int64 {
	return int64(run.Finished.Sub(cmp.Or(run.Approved, run.Started)).Seconds())
}

// markCampaign sets the steps of a campaign from its newest run record and, while it runs or after it failed, its history.
func (r *flowReader) markCampaign(f *Flow, id string, run *ProgramRun) {
	approve := &f.Steps[0]
	switch run.Status {
	case runAwaiting:
		approve.State, approve.Needs, approve.Link = StepWaiting, "Approve the run before CEAP sends anything.", "/programs/"+id+"/runs/"+run.ID
		return
	case runRejected:
		approve.State, approve.Reason = StepFailedState, "A person rejected this run."
		return
	case runSucceeded, runPartial:
		markAll(f, StepDoneState)
		r.skipDryRun(f, run)
		return
	}
	approve.State = StepDoneState
	t, _ := TemplateOf(FlowCampaign)
	p := r.progress(MachineRun, r.live.ExecutionARN("ceap-"+r.in.Stage+"-"+MachineRun, run.ID))
	if run.Status == runFailed && p.Failed == "" {
		failStep(&f.Steps[1], cmp.Or(run.ErrorCode, p.Error))
		return
	}
	if run.Status == runFailed && p.Error == "" {
		p.Error = run.ErrorCode
	}
	r.markProgress(f, t, MachineRun, p)
}

func (r *flowReader) skipDryRun(f *Flow, run *ProgramRun) {
	if run.Mode != "dry_run" {
		return
	}
	t, _ := TemplateOf(FlowCampaign)
	for i, s := range t.Steps {
		if s.Skips {
			f.Steps[i].State, f.Steps[i].Text = StepSkippedInDry, "Skipped in a dry run"
		}
	}
}

// understand draws "Understand with models" from the finder run records: its executions are named by the cube run, not
// by the family, so the records are what says when it ran and how each finder ended.
func (r *flowReader) understand() *Flow {
	if len(r.in.Finders) == 0 {
		return nil
	}
	f := r.newFlow(FlowUnderstand, FlowUnderstand)
	var last time.Time
	models, ideas := StepNotStarted, StepNotStarted
	for _, run := range r.in.Finders {
		last = maxTime(last, run.At)
		state := finderStep(run.State)
		if run.Finder == "ideas" {
			ideas = state
		} else if models != StepDoneState {
			models = state
		}
	}
	f.Last = &LastRun{ID: FlowUnderstand, At: last, Result: "succeeded", Source: SourceGate}
	f.Steps[0].State, f.Steps[1].State, f.Steps[2].State = StepDoneState, models, ideas
	f.Steps[3].State = ideas
	return f
}

func finderStep(state string) string {
	switch state {
	case "succeeded", "skipped":
		return StepDoneState
	case "failed":
		return StepFailedState
	}
	return StepNotStarted
}

func maxTime(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}
