package pipeline

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/plain"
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
		accept.State, accept.Needs = StepWaiting, "Decide in What CEAP learned: use the first model if it passed its checks, or learn it in full."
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
	f.Title, f.Test = programTitle(p.ID), p.Test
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

const (
	FlowRecipeTrain      = "recipe-train"
	FlowRecipeScore      = "recipe-score"
	FlowRecipeExperiment = "recipe-experiment"
	FlowRecipeEvents     = "recipe-events"
	recipeFlowEvents     = "events"
)

// RecipeFlow is one model recipe of the family with the schedules of its live version and its newest runs.
type RecipeFlow struct {
	ID, Title string
	// Test is whether a build made the recipe to test CEAP; the Pipeline folds its flows away from the real ones.
	Test bool
	// Hidden is whether the recipe list folds the recipe away: a person hid it, or its data is not in the family.
	Hidden bool
	// Refused is why CEAP refused the last learn run of the recipe's outcome, which a scheduled run meets again.
	Refused string
	// Units names the recipe's units the way a count of them reads, such as zone-hours or customers.
	Units string
	// Draft is whether the recipe is not live yet: the Pipeline draws its learn and pick flows as not started until a
	// person accepts it, so the recipe page's link to them always lands on a flow.
	Draft     bool
	Schedules map[string]string
	Paused    map[string]bool
	Runs      []modelrecipe.Run
	// Rules are the recipe's filter rules by name, so a step reads a set-aside reason by what the rule checks.
	Rules map[string]string
	// Trained is the engine the newest train run trained on, from the record of the model version it made.
	Trained Trained
}

// Trained is what trained the model of one train run, by its model record: the backend, such as glue or sagemaker,
// and the job's name when the record keeps it.
type Trained struct {
	RunID, Backend, Job string
}

var recipeKinds = map[string]string{
	modelrecipe.FlowTrain: FlowRecipeTrain, modelrecipe.FlowScore: FlowRecipeScore,
	modelrecipe.FlowExperiment: FlowRecipeExperiment, recipeFlowEvents: FlowRecipeEvents,
}

var recipeFlowTitles = map[string]string{
	FlowRecipeTrain: "learn", FlowRecipeScore: "pick targets", FlowRecipeExperiment: "try a change", FlowRecipeEvents: "answer each event",
}

// BlockWords names each recipe block as a step in plain words.
var BlockWords = map[string]string{
	modelrecipe.BlockData: "Read the data", modelrecipe.BlockFeatures: "Build the features", modelrecipe.BlockTarget: "Mark the target",
	modelrecipe.BlockTrain: "Train the model", modelrecipe.BlockJudge: "Judge it against the bar", modelrecipe.BlockAccept: "Accept it",
	modelrecipe.BlockScore: "Score each unit", modelrecipe.BlockStore: "Store the scores", modelrecipe.BlockMonitor: "Watch the scores",
	modelrecipe.BlockFilter: "Drop who may not be asked", modelrecipe.BlockSelect: "Pick the targets", modelrecipe.BlockArm: "Hold some back to measure",
	modelrecipe.BlockSend: "Send the list", modelrecipe.BlockMeasure: "Measure the result",
	modelrecipe.BlockSetup: "Set up the test", modelrecipe.BlockTrial: "Run the trial", modelrecipe.BlockCompare: "Compare on the same folds",
	modelrecipe.BlockPromote: "Promote the better one",
}

var eventBlocks = []string{modelrecipe.BlockScore, modelrecipe.BlockFilter, modelrecipe.BlockArm, modelrecipe.BlockSend}

var blockPersons = map[string]string{modelrecipe.BlockAccept: PersonAccept, modelrecipe.BlockSend: PersonApprove, modelrecipe.BlockPromote: PersonAccept}

// recipeMachineStates are the states of the block runner machine past its first block; the steps read their state from
// the run record, so the first step binds the start and every other state is hidden.
var recipeMachineStates = []string{"Advance", "BlockKind", "Collect", "Done", "Failed", "Finish", "FinishFailed", "GateBlock", "GateGlueBlock", "Gated", "NextBlock", "OwnerUnit", "Park", "Parked", "Prepare", "Refused", "RunArm", "RunBlock", "RunGlue", "RunKind", "Settle", "Waiting"}

// trainCandidateStates are the train machine's candidate branch: the preflight, the export, the Map over candidates with
// its slot lease, and the judge step.
var trainCandidateStates = []string{"AppJob", "AppScores", "AppTrained", "CandidateFailed", "CandidateKind", "CandidateRefused", "CandidateTask", "EachCandidate", "EmbedKind", "EmbedRun", "ExportKind", "FailedSlotHeld", "GateExport", "JudgeArgs", "Preflight", "ReadCandidate", "ReleaseFailedSlot", "ReleaseSlot", "ReserveCandidate", "RunExport", "SageMakerAgain", "SageMakerRetryable", "SageMakerWait", "SettleCandidate", "SettleExport", "SettleFailedCandidate", "SettleFailedExport", "SlotHeld", "SlotPooled", "SlotWaitFailed", "TakeSlot", "TrainJob"}

func recipeTemplate(kind, flow string, blocks []string, triggers []TriggerTemplate) Template {
	t := Template{Kind: kind, Title: "Recipe: " + recipeFlowTitles[kind], Triggers: triggers}
	for i, b := range blocks {
		bind := Bind{Kind: BindLambda, Name: "recipe-events"}
		if flow != recipeFlowEvents {
			bind = Bind{Kind: BindSFN, Name: "recipe-" + flow}
		}
		if i == 0 && flow != recipeFlowEvents {
			bind.States = []string{"ReadInput", "Start"}
		}
		t.Steps = append(t.Steps, StepTemplate{Name: BlockWords[b], Binds: []Bind{bind}, Person: blockPersons[b]})
	}
	if flow == modelrecipe.FlowTrain {
		t.Hidden = map[string][]string{"recipe-" + flow: append(slices.Clone(recipeMachineStates), trainCandidateStates...)}
	} else if flow != recipeFlowEvents {
		t.Hidden = map[string][]string{"recipe-" + flow: recipeMachineStates}
	}
	return t
}

var recipeTemplates = []Template{
	recipeTemplate(FlowRecipeTrain, modelrecipe.FlowTrain, modelrecipe.Flows[modelrecipe.FlowTrain], []TriggerTemplate{{Words: "On its train schedule"}, {Words: "When you press Run"}}),
	recipeTemplate(FlowRecipeScore, modelrecipe.FlowScore, modelrecipe.Flows[modelrecipe.FlowScore], []TriggerTemplate{{Words: "On its score schedule"}, {Words: "When you press Run"}}),
	recipeTemplate(FlowRecipeExperiment, modelrecipe.FlowExperiment, modelrecipe.Flows[modelrecipe.FlowExperiment], []TriggerTemplate{{Words: "When you try a change"}}),
	recipeTemplate(FlowRecipeEvents, recipeFlowEvents, eventBlocks, []TriggerTemplate{{Words: "When an event arrives"}}),
}

// RecipeFlowLink is the recipe page of a recipe, with the block to open when one is named.
func RecipeFlowLink(family, recipeID, block string) string {
	link := "/data/" + family + "/recipes/" + recipeID
	if block != "" {
		link += "?block=" + block
	}
	return link
}

// RecipeFlowID is the id of one recipe flow on the Pipeline tab, which the recipe page links to.
func RecipeFlowID(flow, recipeID string) string { return recipeKinds[flow] + ":" + recipeID }

var recipeFlowOrder = []string{modelrecipe.FlowTrain, modelrecipe.FlowScore, modelrecipe.FlowExperiment, recipeFlowEvents}

// recipeFlowOf draws one flow of a recipe when it has a run or a schedule.
func (r *flowReader) recipeFlowOf(rf *RecipeFlow, flow string) *Flow {
	runs := filterRecipeRuns(rf.Runs, flow)
	draft := rf.Draft && (flow == modelrecipe.FlowTrain || flow == modelrecipe.FlowScore)
	if len(runs) == 0 && recipeNext(rf.Schedules[flow], r.in.Now).IsZero() && !draft {
		return nil
	}
	return r.recipeFlow(rf, flow, runs)
}

func filterRecipeRuns(runs []modelrecipe.Run, flow string) []modelrecipe.Run {
	var out []modelrecipe.Run
	for i := range runs {
		if runs[i].Flow == flow && runs[i].Input.Mode != modelrecipe.ModeSingle {
			out = append(out, runs[i])
		}
	}
	slices.SortStableFunc(out, func(a, b modelrecipe.Run) int { return b.StartedAt.Compare(a.StartedAt) })
	return out
}

func (r *flowReader) recipeFlow(rf *RecipeFlow, flow string, runs []modelrecipe.Run) *Flow {
	kind := recipeKinds[flow]
	f := r.newFlow(kind, RecipeFlowID(flow, rf.ID))
	f.Title = rf.Title + ": " + recipeFlowTitles[kind]
	f.Test, f.Hidden = rf.Test, rf.Hidden
	f.Link = RecipeFlowLink(r.in.Family.ID, rf.ID, "")
	blocks := modelrecipe.Flows[flow]
	if flow == recipeFlowEvents {
		blocks = eventBlocks
	}
	for i, b := range blocks {
		f.Steps[i].Block, f.Steps[i].Group = b, blockGroups[b]
		f.Steps[i].Link = RecipeFlowLink(r.in.Family.ID, rf.ID, b)
		f.Steps[i].Name = plain.Units(f.Steps[i].Name, rf.Units)
	}
	r.recipeTriggers(f, rf, flow)
	recipeNotes(f, rf, flow)
	if len(runs) == 0 {
		if rf.Refused != "" && flow == modelrecipe.FlowTrain {
			markRefused(f, rf.Refused)
		}
		if r.in.Engineer {
			f.Diagram = diagramOf(f, r.recipeMachine(flow), blocks, nil, Trained{})
		}
		return f
	}
	r.summariseRecipe(f, runs)
	markRecipeRun(f, blocks, &runs[0], rf, stepLinks{r.in.Family.ID, rf.ID})
	if rf.Refused != "" && flow == modelrecipe.FlowTrain {
		markRefused(f, rf.Refused)
	}
	f.Verdict, f.History, f.Model = verdictOf(f, &runs[0]), historyOf(runs), modelOf(r.in.Family.ID, rf.ID, &runs[0])
	if r.in.Engineer {
		f.Diagram = diagramOf(f, r.recipeMachine(flow), blocks, &runs[0], rf.Trained)
	}
	return f
}

// recipeMachine is the state machine that runs a recipe flow, or "" for the events flow, which a Lambda runs.
func (r *flowReader) recipeMachine(flow string) string {
	if flow == recipeFlowEvents {
		return ""
	}
	return r.fullName(Bind{Kind: BindSFN, Name: "recipe-" + flow})
}

// recipeNotes says why a recipe flow does not run as drawn: not live yet, refused or paused.
func recipeNotes(f *Flow, rf *RecipeFlow, flow string) {
	if rf.Draft {
		f.State, f.Decision = FlowProposed, "Accept it on the recipe page"
		f.Note = "Not live yet: it runs only after you accept it on the recipe page."
	}
	if rf.Refused != "" && flow == modelrecipe.FlowTrain {
		f.Note = plain.Text("CEAP refused the last run: " + rf.Refused + ". A scheduled run is refused again until the data holds enough examples.")
	}
	if rf.Paused[flow] {
		f.Note = "Paused after " + strconv.Itoa(modelrecipe.FailsToPause) + " failed runs in a row. A run you start yourself clears the pause."
	}
}

// recipeTriggers sets a recipe flow's schedule trigger and next run from the recipe's live schedule; a recipe with no
// schedule lists only the manual start, since a schedule that is not there is no trigger.
func (r *flowReader) recipeTriggers(f *Flow, rf *RecipeFlow, flow string) {
	schedule := rf.Schedules[flow]
	if flow == modelrecipe.FlowTrain || flow == modelrecipe.FlowScore {
		f.Triggers[0].Words, f.Triggers[0].Enabled = recipeScheduleWords(schedule), !recipeNext(schedule, r.in.Now).IsZero() && !rf.Paused[flow]
		if schedule != "on_new_version" && recipeNext(schedule, r.in.Now).IsZero() && !rf.Paused[flow] {
			f.Triggers = f.Triggers[1:]
		}
	}
	if next := recipeNext(schedule, r.in.Now); !next.IsZero() && !rf.Paused[flow] {
		f.Next = next
	}
}

// markRefused marks each step of a flow whose last run CEAP refused as refused, with the reason from the run's own
// refusal record in words, so no step reads Not started or Done.
func markRefused(f *Flow, reason string) {
	why := plain.Text("CEAP refused the last run: " + reason + ".")
	for i := range f.Steps {
		f.Steps[i].State, f.Steps[i].Reason, f.Steps[i].Text = StepRefused, why, why
	}
}

// summariseRecipe reads the last run, typical time and cost of a recipe flow from its run records.
func (r *flowReader) summariseRecipe(f *Flow, runs []modelrecipe.Run) {
	last := &runs[0]
	f.Last = &LastRun{ID: last.RunID, At: last.StartedAt, Result: recipeResult(last.State), Source: SourceRunRecord}
	if last.Input.Mode == modelrecipe.ModePractice {
		f.Last.Words = "practice run on a past day"
	}
	var ok []int64
	var month float64
	for i := range runs {
		run := &runs[i]
		if run.State == modelrecipe.RunPassed && run.EndedAt != nil {
			ok = append(ok, int64(run.Worked().Seconds()))
		}
		if r.in.Now.Sub(run.StartedAt) <= monthWindow {
			month += runCost(run, false)
		}
	}
	f.Typical = TypicalOf(ok, SourceRunRecord)
	r.finishLast(f, last.StartedAt, time.Time{}, last.State == modelrecipe.RunRunning)
	if last.EndedAt != nil && !f.Running {
		f.Last.Seconds = int64(last.Worked().Seconds())
	}
	f.Cost = Cost{PerRunUSD: runCost(last, true), PerMonthUSD: month, Source: SourceGate, Known: true}
}

// runCost sums a run's block costs; a block carried from the run it resumed counts only when carried is set, so a
// month of runs counts each block once.
func runCost(run *modelrecipe.Run, carried bool) float64 {
	var usd float64
	for k := range run.Blocks {
		if b := run.Blocks[k]; carried || b.State != "carried" {
			usd += b.CostUSD
		}
	}
	return usd
}

func recipeResult(state string) string {
	switch state {
	case modelrecipe.RunPassed, modelrecipe.RunResumed:
		return runSucceeded
	case modelrecipe.RunFailed, modelrecipe.RunExpired:
		return runFailed
	case modelrecipe.RunWaiting:
		return runAwaiting
	}
	return runRunning
}

// markRecipeRun sets each block step from the newest run record: its state, counts and sentence.
func markRecipeRun(f *Flow, blocks []string, run *modelrecipe.Run, rf *RecipeFlow, links stepLinks) {
	units := rf.Units
	reached := false
	for i, b := range blocks {
		s := &f.Steps[i]
		st, ok := run.Blocks[b]
		if !ok {
			if !reached && run.State == modelrecipe.RunRunning {
				s.State, reached = StepRunningState, true
			}
			continue
		}
		state, text := modelrecipe.Shown(st, units)
		s.Text, s.Verdict, s.LastSeconds = text, st.Verdict, st.Seconds
		recordStep(s, b, st, run, rf, links)
		switch state {
		case modelrecipe.RunPassed, "carried":
			s.State = StepDoneState
			markOutcome(s, b, st.Sentence)
			honestTick(s, b, st, run)
		case modelrecipe.RunSkipped:
			s.State, s.Reason = StepSkippedInDry, text
		case modelrecipe.RunFailed:
			s.State, s.Reason, s.Next = StepFailedState, plain.Units(plain.Failure(cmp.Or(st.Sentence, run.Error, genericFailure.Words)), units), "Open the recipe and run this block again."
			s.Text = s.Reason
			reached = true
		case "waiting":
			s.State, s.Needs = StepWaiting, waitWords(b)
			reached = true
		default:
			s.State = StepRunningState
		}
	}
	if run.State == modelrecipe.RunWaiting && run.WaitingBlock != "" {
		if i := slices.Index(blocks, run.WaitingBlock); i >= 0 {
			f.Steps[i].State, f.Steps[i].Needs = StepWaiting, waitWords(run.WaitingBlock)
		}
	}
	if run.State == modelrecipe.RunExpired {
		f.Note = "No one approved this list in " + strconv.Itoa(modelrecipe.WaitDays) + " days, so it was not sent."
	}
}

var (
	sendCounts    = regexp.MustCompile(`\bSent (\d+), .*?(\d+) failed`)
	measureWindow = regexp.MustCompile(`^measuring, \d+ of \d+ days`)
)

// markOutcome reads what a finished send or measure block did: a send whose every unit failed failed, and a measure
// still inside its window is still running.
func markOutcome(s *FlowStep, block, sentence string) {
	switch block {
	case modelrecipe.BlockSend:
		if m := sendCounts.FindStringSubmatch(sentence); len(m) == 3 && m[1] == "0" && m[2] != "0" {
			s.State, s.Reason, s.Next = StepFailedState, "Every send of this list failed, so nobody got it.", "Open the recipe, check the send route, then run it again."
		}
	case modelrecipe.BlockMeasure:
		if measureWindow.MatchString(sentence) {
			s.State = StepRunningState
		}
	}
}

// plainSentence words a block's sentence through the shared wording layer, as the recipe page does.
func plainSentence(text string) string {
	return plain.Text(text)
}

func waitWords(block string) string {
	if block == modelrecipe.BlockSend {
		return "Approve this list on the recipe page before CEAP sends it."
	}
	return "Accept the new model on the recipe page."
}

// recipeScheduleWords says a recipe schedule, such as "daily 02:00" or "weekly MON 03:00", in words.
func recipeScheduleWords(s string) string {
	parts := strings.Fields(s)
	switch {
	case len(parts) == 2 && parts[0] == "daily":
		return "Every day " + parts[1] + " UTC"
	case len(parts) == 3 && parts[0] == "weekly":
		return "Every " + dayNames[parts[1]].String() + " " + parts[2] + " UTC"
	case len(parts) == 3 && parts[0] == "monthly":
		return "Every month on day " + parts[1] + ", " + parts[2] + " UTC"
	case s == "on_new_version":
		return "On each new version of the data"
	}
	return "Only when you start it"
}

// recipeNext is the next time a recipe schedule fires after now, or zero when it runs only when started.
func recipeNext(s string, now time.Time) time.Time {
	parts := strings.Fields(s)
	if len(parts) < 2 {
		return time.Time{}
	}
	at, err := time.Parse("15:04", parts[len(parts)-1])
	if err != nil {
		return time.Time{}
	}
	now = now.UTC()
	next := time.Date(now.Year(), now.Month(), now.Day(), at.Hour(), at.Minute(), 0, 0, time.UTC)
	fits := func(time.Time) bool { return true }
	switch {
	case parts[0] == "weekly" && len(parts) == 3:
		day, ok := dayNames[parts[1]]
		if !ok {
			return time.Time{}
		}
		fits = func(t time.Time) bool { return t.Weekday() == day }
	case parts[0] == "monthly" && len(parts) == 3:
		d, err := strconv.Atoi(parts[1])
		if err != nil {
			return time.Time{}
		}
		fits = func(t time.Time) bool { return t.Day() == d }
	case parts[0] != "daily" || len(parts) != 2:
		return time.Time{}
	}
	for i := 0; i < 62 && (!next.After(now) || !fits(next)); i++ {
		next = next.AddDate(0, 0, 1)
	}
	return next
}
