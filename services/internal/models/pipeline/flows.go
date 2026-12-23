package pipeline

import (
	"slices"

	"github.com/quannh0308/ceap/services/internal/act/gap"
)

const (
	BindSFN       = "stepfunctions"
	BindGlue      = "glue"
	BindRule      = "eventbridge"
	BindSchedule  = "scheduler"
	BindRunStatus = "run_status"
	BindLambda    = "lambda"

	FlowCampaign      = "campaign"
	FlowNewData       = "new_data"
	FlowRecheck       = "recheck"
	FlowHealthCheck   = "health_check"
	FlowRelearn       = "relearn"
	FlowFirstModel    = "first_model"
	FlowStatusColumns = "status_columns"
	FlowTrainScore    = "train_score"
	FlowLogRun        = "log_run"
	FlowImport        = "import"
	FlowDataRequest   = "data_request"
	FlowInstallApp    = "install_app"
	FlowUnderstand    = "understand_with_models"

	MachineRun          = "run"
	MachineIngest       = "ingest"
	MachineChecks       = "checks"
	MachineMonitorGate  = "monitor-gate"
	MachineBrainLearn   = "brainlearn"
	MachineOutcomeScore = "outcomescore"
	MachineLogRun       = "logrun"
	MachineImport       = "import"
	MachineTrain        = "train"
	MachineUnderstand   = "understand-with-models"

	PersonApprove = "approve"
	PersonAccept  = "accept"
	PersonAnswer  = "answer"

	CardCube     = "cube"
	CardFinder   = "finder"
	CardOutcome  = "outcome"
	CardOutside  = "outside"
	CardProposal = "proposal"
)

var CardFlows = map[string]string{
	CardCube: FlowNewData, CardFinder: FlowUnderstand, CardOutcome: FlowTrainScore, CardOutside: FlowImport,
}

var UnderstandStates = []string{"PickFinders", "GateFinders", "BuildProfiles", "RunFinders", "Analyst", "CheckHypotheses", "ProposeActions", "Refresh"}

// Bind names the AWS resource behind a plain step: a machine and its states, a Glue job, a rule, a schedule, the
// run record's status or the API Lambda. Names are the part after "ceap-<stage>-".
type Bind struct {
	Kind   string   `json:"kind"`
	Name   string   `json:"name"`
	States []string `json:"states,omitempty"`
}

// StepTemplate is one step of a flow in plain words, with the resources it runs on.
type StepTemplate struct {
	Name   string `json:"name"`
	Binds  []Bind `json:"binds"`
	Person string `json:"person,omitempty"`
	Skips  bool   `json:"skipsInDryRun,omitempty"`
}

// TriggerTemplate is one way a flow starts, in words, and the resource behind it when one exists.
type TriggerTemplate struct {
	Words string `json:"words"`
	Bind  *Bind  `json:"bind,omitempty"`
}

// Template is one kind of flow: its triggers and steps, and the machine states no step draws, with the reason.
type Template struct {
	Kind     string              `json:"kind"`
	Title    string              `json:"title"`
	Triggers []TriggerTemplate   `json:"triggers"`
	Steps    []StepTemplate      `json:"steps"`
	Hidden   map[string][]string `json:"hidden,omitempty"`
}

func sfn(machine string, states ...string) Bind {
	return Bind{Kind: BindSFN, Name: machine, States: states}
}
func job(name string) Bind   { return Bind{Kind: BindGlue, Name: name} }
func rule(name string) *Bind { return &Bind{Kind: BindRule, Name: name} }
func lambdaAPI() Bind        { return Bind{Kind: BindLambda, Name: "api"} }

// ProgramScheduleSuffix is the schedule name of a program without the "ceap-<stage>-" part.
func ProgramScheduleSuffix(stage, program string) string {
	return gap.ProgramScheduleName(stage, program)[len("ceap-"+stage+"-"):]
}

var newDataSteps = []StepTemplate{
	{Name: "Read the new file", Binds: []Bind{sfn(MachineIngest, "ReadOwnerUnit", "PickInput", "ParseUpload", "ParseImport", "ParseLogs", "SizeInput", "RecordSizing", "CheckCeiling")}},
	{Name: "Load the new version", Binds: []Bind{sfn(MachineIngest, "MarkIngesting", "GateIngest", "RunIngest", "ProposeSchema", "KeepSnapshots"), job("ingest")}},
	{Name: "Profile the columns", Binds: []Bind{sfn(MachineIngest, "MarkProfiling", "GateProfile", "RunProfile", "ReadSummary"), job("profile")}},
	{Name: "Check the data", Binds: []Bind{sfn(MachineIngest, "GateChecks", "RunChecks", "GateAnomaly", "RunAnomaly"), job("checks"), job("anomaly")}},
	{Name: "Build the summary", Binds: []Bind{sfn(MachineIngest, "PlanCube", "HasCubePlan", "GateCube", "RunCube"), job("cube")}},
	{Name: "Find questions to ask", Binds: []Bind{sfn(MachineIngest, "MineQuestions")}},
	{Name: "Mark it ready", Binds: []Bind{sfn(MachineIngest, "MarkReady", "SendDatasetReady", "RefreshHome")}},
	{Name: "Score each version", Binds: []Bind{sfn(MachineOutcomeScore, "ReadScoreRun", "ScoreUnit", "GateScoreFeatures", "ScoreFeaturesRun", "GateScore", "ScoreRun", "ScoreRefresh")}},
}

// Templates are the flows CEAP draws. The binding test checks every name against the CDK stacks, both ways.
var Templates = append([]Template{
	{Kind: FlowCampaign, Title: "Campaign", Triggers: []TriggerTemplate{{Words: "On its schedule"}},
		Steps: []StepTemplate{
			{Name: "Approve the run", Binds: []Bind{{Kind: BindRunStatus, Name: "awaiting_approval"}}, Person: PersonApprove},
			{Name: "Find customers to ask", Binds: []Bind{sfn(MachineRun, "ReadRun", "GateGaps", "GapJob"), job("gaps")}},
			{Name: "Hold back {holdout} as control", Binds: []Bind{sfn(MachineRun, "Choose")}},
			{Name: "Keep to the limits", Binds: []Bind{sfn(MachineRun, "Arbitrate")}, Skips: true},
			{Name: "Send the ask", Binds: []Bind{sfn(MachineRun, "Execute", "ExecuteBatch", "AnyBatchFailed")}, Skips: true},
			{Name: "Record results", Binds: []Bind{sfn(MachineRun, "Complete", "Partial", "EmitCompleted", "EmitPartial", "RefreshHome")}},
		},
		Hidden: map[string][]string{MachineRun: {"ByMode", "UnknownMode", "BatchFailed", "Done", "RecordFailure", "EmitFailed", "RunFailed"}}},
	{Kind: FlowNewData, Title: "When new data lands",
		Triggers: []TriggerTemplate{{Words: "When you upload a file", Bind: rule("upload")}, {Words: "When an import runs"}, {Words: "When a log run lands"}},
		Steps:    newDataSteps,
		Hidden: map[string][]string{
			MachineIngest:       {"RefuseCeiling", "NotPending", "RecordSchemaFailure", "IngestFailed", "Ready", "RecordFailure", "ChecksFailed", "AnomalyFailed", "CubeSkipped", "CubeFailed"},
			MachineOutcomeScore: {"Scored", "ScoreFailed", "ScoreFailedRecorded", "ScoreFeaturesFailed", "ScoreFeaturesFailedRecorded"},
		}},
	{Kind: FlowRecheck, Title: "Check again", Triggers: []TriggerTemplate{{Words: "When you press Check again"}},
		Steps: []StepTemplate{
			{Name: "Check the data", Binds: []Bind{sfn(MachineChecks, "ReadInput", "ReadOwnerUnit", "ReadRows", "ClearSkipped", "GateChecks", "RunChecks", "GateAnomaly", "RunAnomaly"), job("checks")}},
			{Name: "Update the summary", Binds: []Bind{sfn(MachineChecks, "RefreshHome")}},
		},
		Hidden: map[string][]string{MachineChecks: {"RecordChecksSkipped", "RecordAnomalySkipped", "Done"}}},
	{Kind: FlowHealthCheck, Title: "Check models on each new version", Triggers: []TriggerTemplate{{Words: "When a new version is ready", Bind: rule("dataset-ready")}},
		Steps: []StepTemplate{
			{Name: "Wait for the data to settle", Binds: []Bind{sfn(MachineMonitorGate, "ReadEvent", "MarkReady", "QuietTime")}},
			{Name: "Check drift per model", Binds: []Bind{sfn(MachineMonitorGate, "CheckCapsAndStart"), job("monitor")}},
			{Name: "Score with a challenger", Binds: []Bind{job("monitor")}},
			{Name: "Find where the error comes from", Binds: []Bind{job("monitor")}},
			{Name: "Run the automatic repairs", Binds: []Bind{{Kind: BindRule, Name: "model-checked"}, lambdaAPI()}, Person: PersonApprove},
		}},
	{Kind: FlowRelearn, Title: "Every Monday: relearn",
		Triggers: []TriggerTemplate{{Words: "Every Monday 03:00 UTC", Bind: rule("brain-weekly")}, {Words: "When you press Learn"}},
		Steps: []StepTemplate{
			{Name: "Learn from new results", Binds: []Bind{sfn(MachineBrainLearn, "ReadLearnRun", "LearnUnit", "Route", "GateFeatures", "FeaturesRun", "GateLearn", "LearnRun", "LearnRefresh", "ShopRun", "GateShop"), job("brain")}},
			{Name: "Compare with the champion bar", Binds: []Bind{sfn(MachineBrainLearn, "Learned")}},
		},
		Hidden: map[string][]string{MachineBrainLearn: {"ShopFailed", "ShopFailedRecorded", "FirstFailed", "FirstFailedRecorded", "LearnFailed", "LearnFailedRecorded", "FeaturesFailed", "FeaturesFailedRecorded"}}},
	{Kind: FlowFirstModel, Title: "First model on settle", Triggers: []TriggerTemplate{{Words: "When the data settles"}},
		Steps: []StepTemplate{
			{Name: "Find a label", Binds: []Bind{lambdaAPI()}},
			{Name: "Learn a first model (at most 0.50 USD)", Binds: []Bind{sfn(MachineBrainLearn, "GateFirst", "FirstRun"), job("brain")}},
			{Name: "Accept it in What CEAP learned", Binds: []Bind{lambdaAPI()}, Person: PersonAccept},
		}},
	{Kind: FlowStatusColumns, Title: "Status columns on every record", Triggers: []TriggerTemplate{{Words: "After each new version and each campaign run"}},
		Steps: []StepTemplate{
			{Name: "Write quality flag, segment, next step", Binds: []Bind{job("status")}},
			{Name: "Update the summary", Binds: []Bind{lambdaAPI()}},
		}},
	{Kind: FlowTrainScore, Title: "Model train and daily score",
		Triggers: []TriggerTemplate{{Words: "Every Monday 03:00 UTC"}, {Words: "Every day 02:00 UTC", Bind: &Bind{Kind: BindSchedule, Name: "score-daily"}}},
		Steps: []StepTemplate{
			{Name: "Build the features", Binds: []Bind{sfn(MachineTrain, "ReadModel", "IsKnown", "ReadChampion", "ReadOwnerUnit", "NextVersion", "ReadDatasetRows", "OwnModel", "GateFeatures", "Features", "ReadManifest", "Checks", "RecordChecks"), job("features")}},
			{Name: "Train the program's model", Binds: []Bind{sfn(MachineTrain, "GateTrain", "Train", "ReadMetrics", "ReadScores", "Decide", "Promote", "EmitPromoted"), job("train")}},
			{Name: "Score new customers", Binds: []Bind{job("score")}},
		},
		Hidden: map[string][]string{MachineTrain: {"UnknownModel", "FailedChecks", "Reject", "Rejected", "Promoted"}}},
	{Kind: FlowLogRun, Title: "Log runs", Triggers: []TriggerTemplate{{Words: "When a log run starts"}},
		Steps: []StepTemplate{
			{Name: "Find the new log files", Binds: []Bind{sfn(MachineLogRun, "ReadInput", "ReadOwnerUnit", "PickRerun", "ListLogs", "PickNoFiles", "MarkRunning")}},
			{Name: "Copy the log files", Binds: []Bind{sfn(MachineLogRun, "PickCopy", "GateCopy", "Copy", "CopyBatch", "Complete", "CompleteUpload", "SettleCopy", "GateUnpack", "Unpack", "SettleUnpack")}},
			{Name: "Read the log lines", Binds: []Bind{sfn(MachineLogRun, "GateLogs", "RunLogs", "ReadReport", "PickSecond", "GateSecond", "RunSecond"), job("logs")}},
			{Name: "Hand the lines to the load", Binds: []Bind{sfn(MachineLogRun, "StartIngest", "Commit", "RecordRun", "EndRun", "PickAttention", "RecordAttention")}},
		},
		Hidden: map[string][]string{MachineLogRun: {"NoNewFiles", "Busy", "AbortUploads", "RecordSecondSkipped", "Committed", "RecordFailure", "KeepIngestReason", "RunFailed"}}},
	{Kind: FlowImport, Title: "Imports", Triggers: []TriggerTemplate{{Words: "When an import starts"}},
		Steps: []StepTemplate{
			{Name: "Size the source", Binds: []Bind{sfn(MachineImport, "ReadInput", "PickMode", "ListSource", "RecordEstimate", "MarkEstimated")}},
			{Name: "Copy from the source", Binds: []Bind{sfn(MachineImport, "MarkCopying", "ReadOwnerUnit", "ReadCopyEstimate", "GateCopy", "Copy", "CopyBatch", "Complete", "CompleteUpload", "SettleCopy", "PickVerify", "VerifyChecksum")}},
			{Name: "Hand the copy to the load", Binds: []Bind{sfn(MachineImport, "StartIngest")}},
		},
		Hidden: map[string][]string{MachineImport: {"Estimated", "NotEstimated", "AbortUploads", "RecordFailure", "ImportFailed"}}},
	{Kind: FlowDataRequest, Title: "Data request", Triggers: []TriggerTemplate{{Words: "Once, when you accept it"}},
		Steps: []StepTemplate{
			{Name: "Ask the data owner", Binds: []Bind{lambdaAPI()}},
			{Name: "Wait for the answer", Binds: []Bind{lambdaAPI()}, Person: PersonAnswer},
			{Name: "Load the new version", Binds: []Bind{sfn(MachineIngest, "RunIngest")}},
		}},
	{Kind: FlowUnderstand, Title: "Understand with models", Triggers: []TriggerTemplate{{Words: "After each cube", Bind: rule("cube-ready")}, {Words: "Every day 04:00 UTC, for versions not run yet", Bind: rule("catch-up-daily")}},
		Steps: []StepTemplate{
			{Name: "Build the profiles", Binds: []Bind{sfn(MachineUnderstand, UnderstandStates[0], UnderstandStates[1], UnderstandStates[2]), job("profiles")}},
			{Name: "Run the models", Binds: []Bind{sfn(MachineUnderstand, UnderstandStates[3]), job("find-forecast"), job("find-segments"), job("find-anomalies"), job("find-changes")}},
			{Name: "Test the analyst's ideas", Binds: []Bind{sfn(MachineUnderstand, UnderstandStates[4], UnderstandStates[5]), job("hypotheses")}},
			{Name: "Propose actions", Binds: []Bind{sfn(MachineUnderstand, UnderstandStates[6], UnderstandStates[7]), lambdaAPI()}, Person: PersonAccept},
		},
		Hidden: map[string][]string{MachineUnderstand: {"AlreadyRun", "AnomaliesFailed", "AnomaliesNotRun", "AnomaliesRan", "BuildFamilyProfiles", "ChangesFailed", "ChangesNotRun", "ChangesRan", "CheckFailed", "ClaimCube", "ForecastFailed", "ForecastNotRun", "ForecastRan", "FromCube", "GateHypotheses", "HasFinders", "HasIdeas", "HasQuery", "JudgeCheck", "JudgePlan", "LoadHypotheses", "NeedsFamilyProfiles", "NeedsProfiles", "PickAnomalies", "PickChanges", "PickForecast", "PickNext", "PickNextAfterFailure", "PickSegments", "PlanCheck", "ReadInput", "ReadOwnerUnit", "RecordAnomaliesFailed", "RecordChangesFailed", "RecordFailure", "RecordFamilyProfilesFailed", "RecordForecastFailed", "RecordProfilesFailed", "RecordSegmentsFailed", "RecordSkip", "RecordSkips", "RefreshKnowledge", "Refused", "ReserveFinder", "ReviewHypotheses", "RunAnomalies", "RunChanges", "RunCheck", "RunFailed", "RunForecast", "RunSegments", "SegmentsFailed", "SegmentsNotRun", "SegmentsRan", "StartNext", "StartNextAfterFailure", "Understood", "WriteHypotheses"}}},
	{Kind: FlowInstallApp, Title: "Install an app", Triggers: []TriggerTemplate{{Words: "Once, when you install it"}},
		Steps: []StepTemplate{{Name: "Install the app", Binds: []Bind{lambdaAPI()}, Person: PersonAccept}}},
}, recipeTemplates...)

// TemplateOf finds the template of a flow kind.
func TemplateOf(kind string) (Template, bool) {
	i := slices.IndexFunc(Templates, func(t Template) bool { return t.Kind == kind })
	if i < 0 {
		return Template{}, false
	}
	return Templates[i], true
}

// BoundStates lists, per machine, every state a step binds and every hidden state.
func BoundStates() (bound, hidden map[string][]string) {
	bound, hidden = map[string][]string{}, map[string][]string{}
	for _, t := range Templates {
		for _, s := range t.Steps {
			for _, b := range s.Binds {
				if b.Kind == BindSFN {
					bound[b.Name] = appendNew(bound[b.Name], b.States...)
				}
			}
		}
		for m, states := range t.Hidden {
			hidden[m] = appendNew(hidden[m], states...)
		}
	}
	return bound, hidden
}

// BoundNames lists the Glue jobs, rules and schedules the templates name, by kind.
func BoundNames() map[string][]string {
	out := map[string][]string{}
	add := func(b Bind) {
		if b.Kind == BindGlue || b.Kind == BindRule || b.Kind == BindSchedule {
			out[b.Kind] = appendNew(out[b.Kind], b.Name)
		}
	}
	for _, t := range Templates {
		for _, tr := range t.Triggers {
			if tr.Bind != nil {
				add(*tr.Bind)
			}
		}
		for _, s := range t.Steps {
			for _, b := range s.Binds {
				add(b)
			}
		}
	}
	return out
}

func appendNew(list []string, items ...string) []string {
	for _, it := range items {
		if !slices.Contains(list, it) {
			list = append(list, it)
		}
	}
	slices.Sort(list)
	return list
}
