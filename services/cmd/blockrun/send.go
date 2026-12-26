package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/glue"
	awslambda "github.com/aws/aws-sdk-go-v2/service/lambda"

	"github.com/quannh0308/ceap/services/internal/act/arbiter"
	"github.com/quannh0308/ceap/services/internal/act/executor/appcall"
	"github.com/quannh0308/ceap/services/internal/act/executor/ask"
	"github.com/quannh0308/ceap/services/internal/act/executor/route"
	"github.com/quannh0308/ceap/services/internal/act/program"
	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
	"github.com/quannh0308/ceap/services/internal/models/recipelists"
	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

const (
	SendDelivered = "delivered"
	SendFailed    = "failed"
	SendDeferred  = "deferred"
	SendDropped   = "dropped"
	SendRetries   = 3
	stateWaiting  = "waiting"
	stateSent     = "sent"
	stateListed   = "listed"
	statePractice = "practice"
	sendSource    = "recipe"
)

// SendBackoff is the wait before each retry of a transient executor failure.
var SendBackoff = []time.Duration{time.Second, 4 * time.Second, 16 * time.Second}

// SendTimeBudget bounds the executor calls of one send block, inside blockrun's 300 s limit with room to write the
// lists after.
var SendTimeBudget = 240 * time.Second

// ActionWorst is the longest one route action can hold the executor: every try times out and every backoff is slept.
var ActionWorst = time.Duration(route.Retries+1)*ask.WebhookTimeout + sumDurations(route.Backoffs)

const (
	ReasonOutOfTime = "not tried: the send ran out of time, the next run tries again"
	ReasonRouteDown = "not tried: the route failed every action of the batch before"
)

func sumDurations(ds []time.Duration) time.Duration {
	var t time.Duration
	for _, d := range ds {
		t += d
	}
	return t
}

type optOutReader interface {
	FindOptedOut(ctx context.Context, programID string, personKeys []string) (map[string]bool, error)
}

type listStore interface {
	Get(ctx context.Context, recipeID, listDate, runID string) (recipelists.List, error)
	Put(ctx context.Context, l recipelists.List) error
	SetMeasure(ctx context.Context, recipeID, listDate, runID, words, at string) error
	Lists(ctx context.Context, recipeID string) ([]recipelists.List, error)
}

type actionReader interface {
	ListRunActions(ctx context.Context, runID string) ([]store.Action, error)
}

type runWriter interface {
	PutRun(ctx context.Context, r store.Run) error
}

type programStore interface {
	GetProgramVersion(ctx context.Context, id string, version int) (program.Version, error)
	PutProgramVersion(ctx context.Context, v program.Version) error
}

type executorReader interface {
	GetExecutorConfig(ctx context.Context, programID, kind string) (store.ExecutorConfig, error)
}

type moveReader interface {
	Moves(ctx context.Context, recipeID string, limit int32) ([]mr.MoveRecord, error)
}

// SendDeps are the stores and the executor call the send block uses.
type SendDeps struct {
	OptOuts   optOutReader
	Lists     listStore
	Budgets   arbiter.BudgetStore
	Actions   actionReader
	Runs      runWriter
	Programs  programStore
	Executors executorReader
	Buckets   appcall.BucketStore
	Moves     moveReader
	Invoke    func(ctx context.Context, payload []byte) error
	Sleep     func(ctx context.Context, d time.Duration) error
	// StartLists starts the job that writes a run's lists into the lake from the manifest at key; it answers the job run id.
	StartLists func(ctx context.Context, key string) (string, error)
}

func newSendDeps(db *dynamodb.Client, lam *awslambda.Client, gl *glue.Client, table, executor, listsJob string) *SendDeps {
	return &SendDeps{OptOuts: store.NewOptOuts(db, table), Lists: recipelists.New(db, table), Budgets: arbiter.NewDynamoBudgets(db, table),
		Actions: store.NewActions(db, table), Runs: store.NewRuns(db, table), Programs: store.NewPrograms(db, table), Executors: store.NewExecutors(db, table),
		Buckets: store.NewRateBuckets(db, table, ""), Moves: mr.NewStore(db, nil, table, ""), Sleep: sleep,
		Invoke:     func(ctx context.Context, payload []byte) error { return invokeExecutor(ctx, lam, executor, payload) },
		StartLists: func(ctx context.Context, key string) (string, error) { return startListsJob(ctx, gl, listsJob, key) }}
}

func startListsJob(ctx context.Context, gl *glue.Client, job, key string) (string, error) {
	if job == "" {
		return "", errors.New("this stage has no lists job")
	}
	out, err := gl.StartJobRun(ctx, &glue.StartJobRunInput{JobName: aws.String(job), Arguments: map[string]string{"--manifest_key": key}})
	if err != nil {
		return "", err
	}
	return aws.ToString(out.JobRunId), nil
}

// lakeManifest names what the lists job writes for one list: its tables, its rows and the run they belong to.
type lakeManifest struct {
	Family        string `json:"family"`
	RecipeID      string `json:"recipeId"`
	Personal      bool   `json:"personal"`
	TargetsTable  string `json:"targetsTable"`
	RejectsTable  string `json:"rejectsTable"`
	RunID         string `json:"runId"`
	ListDate      string `json:"listDate"`
	RecipeVersion int    `json:"recipeVersion"`
	ModelVersion  int    `json:"modelVersion"`
	Trigger       string `json:"trigger"`
	UnitKind      string `json:"unitKind"`
	Practice      bool   `json:"practice"`
	ListKey       string `json:"listKey"`
	RejectsKey    string `json:"rejectsKey"`
}

// writeToLake hands the list to the lists job, which writes it into the recipe's lake tables. The list is already
// stored and maybe sent, so a job that does not start is named on the list item and in the output, never retried
// by failing the block.
func writeToLake(ctx context.Context, b *runner.BlockInput, item *recipelists.List) string {
	m := lakeManifest{Family: b.Recipe.Family, RecipeID: b.Recipe.RecipeID, Personal: b.Recipe.IsPersonUnit(),
		TargetsTable: lakeTable(b.Recipe.Family, "targets", b.Recipe.RecipeID), RejectsTable: lakeTable(b.Recipe.Family, "rejects", b.Recipe.RecipeID),
		RunID: item.RunID, ListDate: item.ListDate, RecipeVersion: item.RecipeVersion, ModelVersion: item.ModelVersion, Trigger: item.Trigger,
		UnitKind: item.UnitKind, Practice: item.Practice, ListKey: item.ListKey, RejectsKey: snapshotKey(item.RunID, mr.BlockFilter, "rejects")}
	key := snapshotKey(b.Flow.RunID, b.Block, "lake")
	if err := world.Lake.PutJSON(ctx, key, m); err != nil {
		return "not started: " + err.Error()
	}
	if world.Send.StartLists == nil {
		return "not started: this stage has no lists job"
	}
	id, err := world.Send.StartLists(ctx, key)
	if err != nil {
		return "not started: " + err.Error()
	}
	return id
}

func invokeExecutor(ctx context.Context, lam *awslambda.Client, name string, payload []byte) error {
	out, err := lam.Invoke(ctx, &awslambda.InvokeInput{FunctionName: aws.String(name), Payload: payload})
	if err != nil {
		return &runner.BlockTransient{Words: "call the executor: " + err.Error()}
	}
	if out.FunctionError != nil {
		return &runner.BlockPermanent{Words: "the executor failed", Cause: fmt.Sprintf("%s: %s", aws.ToString(out.FunctionError), string(out.Payload))}
	}
	return nil
}

func sendHandler() runner.Handler { return runner.Handler{Kind: runner.KindLambda, Run: runSend} }

// sendResult is what one send did to the list.
type sendResult struct {
	sent, deferred, failed, retried, dropped int
	delivered, failedKey                     string
}

func runSend(ctx context.Context, b *runner.BlockInput) (runner.Output, error) {
	return sendMessages(ctx, b, nil)
}

// sendMessages is the send block; a send app's messages, by unit key, ride on the treated rows to the executor.
func sendMessages(ctx context.Context, b *runner.BlockInput, messages map[string]string) (runner.Output, error) {
	if err := ensureReady(ctx); err != nil {
		return runner.Output{}, err
	}
	data, err := mainData(b)
	if err != nil {
		return runner.Output{}, err
	}
	list, err := readUnits(ctx, data, "targetList")
	if err != nil {
		return runner.Output{}, err
	}
	for i := range list {
		if m := messages[list[i].Key]; m != "" && list[i].Arm == mr.ArmTreated {
			list[i].Message = m
		}
	}
	ref, _ := data["targetList"].(map[string]any)
	listKey, _ := ref["snapshot"].(string)
	s, _ := mr.Settings[mr.SendSettings](b.Recipe.Block(mr.BlockSend))
	item := listItem(b, list, listKey)
	if b.Flow.Mode == mr.ModePractice || b.Flow.Mode == mr.ModeTrial {
		item.SendState = statePractice
		return finishSend(ctx, b, item, sendResult{}, list, "Practice: nothing was sent.")
	}
	wait, err := needsApproval(ctx, b)
	if err != nil || wait {
		return waitForApproval(ctx, b, item, ref, err)
	}
	if s.Kind == mr.SendListOnly || s.Kind == "" {
		item.SendState = stateListed
		return finishSend(ctx, b, item, sendResult{}, list, "Wrote the list; this recipe sends nothing itself.")
	}
	res, list, err := deliver(ctx, b, s, list)
	if err != nil {
		return runner.Output{}, err
	}
	item.SendState = stateSent
	words := fmt.Sprintf("Sent %d, %d deferred by the daily limits, %d failed, %d dropped as opted out.", res.sent, res.deferred, res.failed, res.dropped)
	return finishSend(ctx, b, item, res, list, words)
}

// waitForApproval parks the send: the list is stored as waiting, and the runner ends the execution and frees its slot.
func waitForApproval(ctx context.Context, b *runner.BlockInput, item recipelists.List, ref map[string]any, err error) (runner.Output, error) {
	if err != nil {
		return runner.Output{}, err
	}
	item.SendState = stateWaiting
	item.LakeJob = writeToLake(ctx, b, &item)
	if err := world.Send.Lists.Put(ctx, item); err != nil {
		return runner.Output{}, transient(err)
	}
	return runner.Output{State: runner.StateWaitingApproval, Data: map[string]any{"sent": 0, "practice": false, "waiting": true, "targetList": ref, "lakeJob": item.LakeJob},
		Sentence: "Waiting for your approval of this run's list."}, nil
}

func listItem(b *runner.BlockInput, list []Unit, key string) recipelists.List {
	treated, holdout := armCounts(list)
	m, _ := mr.Settings[mr.MeasureSettings](b.Recipe.Block(mr.BlockMeasure))
	runID := b.Flow.RunID
	if b.Flow.Resume != nil {
		runID = b.Flow.Resume.RunID
	}
	return recipelists.List{RecipeID: b.Flow.RecipeID, ListDate: listDate(b.Flow), RunID: runID, RecipeVersion: b.Flow.RecipeVersion, ModelVersion: b.Flow.ModelVersion,
		Trigger: cmp.Or(b.Flow.Trigger, mr.TriggerManual), UnitKind: b.Recipe.Unit.Kind, Practice: b.Flow.Mode == mr.ModePractice || b.Flow.Mode == mr.ModeTrial,
		Treated: treated, Holdout: holdout, ListKey: key, WindowDays: m.WindowDays, WrittenAt: world.Now().UTC()}
}

func finishSend(ctx context.Context, b *runner.BlockInput, item recipelists.List, res sendResult, list []Unit, words string) (runner.Output, error) {
	key, err := writeUnits(ctx, b, "list", list)
	if err != nil {
		return runner.Output{}, err
	}
	item.ListKey, item.Sent, item.Deferred, item.Failed, item.Dropped = key, res.sent, res.deferred, res.failed, res.dropped
	item.DeliveredKey, item.FailedKey = res.delivered, res.failedKey
	item.LakeJob = writeToLake(ctx, b, &item)
	if err := world.Send.Lists.Put(ctx, item); err != nil {
		return runner.Output{}, transient(err)
	}
	data := map[string]any{"delivered": nullable(res.delivered), "failed": nullable(res.failedKey), "sent": res.sent, "deferred": res.deferred, "failedCount": res.failed,
		"retried": res.retried, "practice": item.Practice, "targetList": tableRef(lakeTable(b.Recipe.Family, "targets", b.Recipe.RecipeID), key),
		"listDate": item.ListDate, "listRun": item.RunID, "lakeJob": item.LakeJob}
	return runner.Output{Data: data, Counts: runner.Counts{In: int64(item.Treated + item.Holdout), Out: int64(res.sent)}, Sentence: words}, nil
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// needsApproval is whether this run's list waits for a person: every run under every_run, and the first run after
// each Accept under first_run. A resume run carries the approval it was started with.
func needsApproval(ctx context.Context, b *runner.BlockInput) (bool, error) {
	approval, err := b.Side("approval")
	if err != nil {
		return false, err
	}
	if _, err := b.Side("rateLimit"); err != nil {
		return false, err
	}
	if a, ok := approval.(*mr.Approval); ok && a != nil {
		return false, nil
	}
	switch b.Recipe.Approve {
	case mr.ApproveEveryRun:
		return true, nil
	case mr.ApproveFirstRun:
		return firstRunSinceAccept(ctx, b.Flow)
	}
	return false, nil
}

func firstRunSinceAccept(ctx context.Context, in mr.FlowInput) (bool, error) {
	moves, err := world.Send.Moves.Moves(ctx, in.RecipeID, 20)
	if err != nil {
		return false, transient(err)
	}
	var accepted time.Time
	for j := range moves {
		m := moves[j]
		if m.Kind == mr.MoveAccept && m.At.After(accepted) {
			accepted = m.At
		}
	}
	lists, err := world.Send.Lists.Lists(ctx, in.RecipeID)
	if err != nil {
		return false, transient(err)
	}
	for j := range lists {
		l := lists[j]
		if l.SendState == stateSent && !l.Practice && l.WrittenAt.After(accepted) {
			return false, nil
		}
	}
	return true, nil
}

// deliver hands the treated rows to the program executor through the arbiter, in batches paced by the recipe's
// token bucket, and writes the delivered and failed lists.
func deliver(ctx context.Context, b *runner.BlockInput, s mr.SendSettings, list []Unit) (sendResult, []Unit, error) {
	spec, version, err := recipeProgram(ctx, b, s)
	if err != nil {
		return sendResult{}, nil, err
	}
	kind := actionKind(s.Kind)
	if _, err := world.Send.Executors.GetExecutorConfig(ctx, spec.Program, actionKind(s.Kind)); err != nil {
		if errors.Is(err, store.ErrExecutorNotConnected) {
			return sendResult{}, nil, permanent("connect the %s route of %s before it sends; nothing was sent", s.Route, spec.Program)
		}
		return sendResult{}, nil, transient(err)
	}
	var res sendResult
	list, res.dropped, err = dropOptedOut(ctx, b.Recipe, spec.Program, list)
	if err != nil {
		return sendResult{}, nil, err
	}
	lim := app.RateLimit{PerSecond: max(b.Recipe.RateLimit.PerSecond, 0.1), Burst: max(b.Recipe.RateLimit.Burst, 1)}
	treated := treatedRows(list)
	deadline := sendDeadline(ctx)
	for start, batchNo := 0, 0; start < len(treated); batchNo++ {
		n := min(lim.Burst, len(treated)-start, int(deadline.Sub(world.Now())/ActionWorst))
		if n <= 0 {
			res.failed += notTried(list, treated[start:], ReasonOutOfTime)
			break
		}
		batch := treated[start : start+n]
		start += n
		if err := paceBatch(ctx, b.Flow.RecipeID, lim, len(batch)); err != nil {
			return sendResult{}, nil, err
		}
		before := res
		if err := sendBatch(ctx, b, spec, version, kind, list, batch, batchNo, deadline, &res); err != nil {
			return sendResult{}, nil, err
		}
		if res.sent == before.sent && res.failed > before.failed {
			res.failed += notTried(list, treated[start:], ReasonRouteDown)
			break
		}
	}
	return finishLists(ctx, b, list, res)
}

// sendDeadline is when the send stops handing actions to the executor: the time budget from now, or earlier when the
// Lambda ends sooner.
func sendDeadline(ctx context.Context) time.Time {
	end := world.Now().Add(SendTimeBudget)
	if d, ok := ctx.Deadline(); ok && d.Add(-60*time.Second).Before(end) {
		return d.Add(-60 * time.Second)
	}
	return end
}

// notTried marks rows the send never handed to the executor as failed with the reason; they reserved no budget.
func notTried(list []Unit, rows []int, reason string) int {
	for _, i := range rows {
		list[i].SendStatus, list[i].DropReason = SendFailed, reason
	}
	return len(rows)
}

func treatedRows(list []Unit) []int {
	var out []int
	for i := range list {
		if list[i].Arm == mr.ArmTreated && list[i].SendStatus == "" {
			out = append(out, i)
		}
	}
	return out
}

func actionKind(sendKind string) string {
	if sendKind == mr.SendHandoff {
		return arbiter.KindHandOff
	}
	return arbiter.KindRoute
}

// recipeProgram is the program the recipe compiles to, stored once per recipe version, so the executors read its
// route action as they read any program's.
func recipeProgram(ctx context.Context, b *runner.BlockInput, s mr.SendSettings) (program.Spec, int, error) {
	spec := mr.CompileProgram(b.Recipe)
	if len(spec.Actions) == 0 {
		spec.Actions = []program.Action{{Kind: actionKind(s.Kind)}}
	}
	version := b.Flow.RecipeVersion
	if _, err := world.Send.Programs.GetProgramVersion(ctx, spec.Program, version); err == nil {
		return spec, version, nil
	} else if !errors.Is(err, program.ErrProgramNotFound) {
		return spec, 0, transient(err)
	}
	body, err := program.MarshalSpec(spec)
	if err != nil {
		return spec, 0, permanent("%v", err)
	}
	v := program.Version{ID: spec.Program, Version: version, SpecYAML: string(body), DatasetID: spec.Dataset, CreatedBy: "recipe " + b.Recipe.RecipeID, CreatedAt: world.Now().UTC()}
	v.Hash = program.HashBundle(program.Bundle{SpecYAML: v.SpecYAML})
	if err := world.Send.Programs.PutProgramVersion(ctx, v); err != nil && !errors.Is(err, program.ErrVersionConflict) {
		return spec, 0, transient(err)
	}
	return spec, version, nil
}

// dropOptedOut marks the treated rows of people who opted out since the list was written; they are never sent.
func dropOptedOut(ctx context.Context, r mr.Recipe, programID string, list []Unit) ([]Unit, int, error) {
	if !r.IsPersonUnit() {
		return list, 0, nil
	}
	var keys []string
	for i := range list {
		if list[i].Arm == mr.ArmTreated {
			keys = append(keys, list[i].Key)
		}
	}
	out, err := world.Send.OptOuts.FindOptedOut(ctx, programID, keys)
	if err != nil {
		return nil, 0, transient(err)
	}
	dropped := 0
	for i := range list {
		if list[i].Arm == mr.ArmTreated && out[list[i].Key] {
			list[i].SendStatus, list[i].DropReason = SendDropped, ReasonOptedOut
			dropped++
		}
	}
	return list, dropped, nil
}

func paceBatch(ctx context.Context, recipeID string, lim app.RateLimit, n int) error {
	id := appcall.BucketID("recipe", recipeID)
	for range n {
		for {
			ok, err := appcall.TakeToken(ctx, world.Send.Buckets, id, lim, world.Now())
			if err != nil {
				return transient(err)
			}
			if ok {
				break
			}
			if err := world.Send.Sleep(ctx, time.Duration(float64(time.Second)/lim.PerSecond)); err != nil {
				return transient(err)
			}
		}
	}
	return nil
}

func actionRunID(b *runner.BlockInput, batch int) string {
	return fmt.Sprintf("rcp-%s-%s-b%03d", b.Flow.RecipeID, b.Flow.RunID, batch)
}

// sendBatch arbitrates one batch, hands the allowed actions to the executor and reads back what each action did.
func sendBatch(ctx context.Context, b *runner.BlockInput, spec program.Spec, version int, kind string, list []Unit, rows []int, batch int, deadline time.Time, res *sendResult) error {
	runID := actionRunID(b, batch)
	if err := world.Send.Runs.PutRun(ctx, store.Run{RunID: runID, ProgramID: spec.Program, ProgramVersion: version, Mode: store.ModeLive, Status: store.StatusRunning,
		RunDay: b.Flow.RunDay, StartedAt: world.Now().UTC(), ApprovedBy: approvedBy(b)}); err != nil && !errors.Is(err, store.ErrRunExists) {
		return transient(err)
	}
	pending := make([]arbiter.Pending, 0, len(rows))
	for _, i := range rows {
		u := &list[i]
		u.ActionID = fmt.Sprintf("%s-%05d", runID, i)
		pending = append(pending, recipePending(b, spec, kind, runID, *u))
	}
	day := arbiter.UTCDay(world.Now())
	decisions, err := arbiter.ArbitrateBatch(ctx, world.Send.Budgets, day, pending)
	if err != nil {
		return transient(err)
	}
	allowed := 0
	for _, d := range decisions {
		if d.Status == store.StatusAllowed {
			allowed++
		}
	}
	if allowed > 0 {
		if err := invokeWithRetry(ctx, b, runID, kind, deadline, res); err != nil {
			return err
		}
	}
	failed, err := readOutcomes(ctx, runID, list, rows, decisions, res)
	if err != nil {
		return err
	}
	return releaseFailed(ctx, day, pending, failed)
}

// releaseFailed gives back the day budget of every action the executor reported failed for good.
func releaseFailed(ctx context.Context, day string, pending []arbiter.Pending, failed map[string]bool) error {
	for j := range pending {
		p := pending[j]
		if !failed[p.Action.ActionID] {
			continue
		}
		if err := arbiter.ReleaseFailed(ctx, world.Send.Budgets, day, p); err != nil {
			return transient(err)
		}
	}
	return nil
}

func approvedBy(b *runner.BlockInput) string {
	if b.Recipe.Approve == mr.ApproveAcceptedVersion {
		return "accepted version"
	}
	return "approved list"
}

func recipePending(b *runner.BlockInput, spec program.Spec, kind, runID string, u Unit) arbiter.Pending {
	detail := map[string]string{"reason": u.Reason}
	if u.Message != "" {
		detail["message"] = u.Message
	}
	value, _ := json.Marshal(detail)
	a := store.Action{RunID: runID, ActionID: u.ActionID, ProgramID: spec.Program, ProgramVersion: b.Flow.RecipeVersion, Subject: u.Key, Kind: kind,
		Status: store.StatusAllowed, Value: string(value), Source: sendSource, Confidence: u.Score, PSuccess: u.Score, EV: u.Score, Arm: u.Arm}
	ru := &arbiter.RecipeUnit{ID: b.Recipe.RecipeID, UnitKind: b.Recipe.Unit.Kind}
	if b.Recipe.Unit.Kind == mr.UnitZoneHour {
		ru.Zone = u.Zone
	} else {
		a.PersonKey = u.Key
	}
	return arbiter.Pending{Action: a, Spec: spec, Priority: spec.Arbitration.Priority, Recipe: ru}
}

// invokeWithRetry calls the executor and retries a transient failure 3 times with backoff; a stub plan forces the
// first tries to fail, so a live check can see the retry.
func invokeWithRetry(ctx context.Context, b *runner.BlockInput, runID, kind string, deadline time.Time, res *sendResult) error {
	payload, _ := json.Marshal(map[string]string{"runId": runID, "kind": kind})
	forced := 0
	if b.Flow.Stub != nil {
		forced = b.Flow.Stub.TransientFails[mr.BlockSend+"_executor"]
	}
	ctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	var err error
	for try := 0; try <= SendRetries; try++ {
		if stop, e := waitToRetry(ctx, try, deadline, res); stop || e != nil {
			return e
		}
		if try < forced {
			err = &runner.BlockTransient{Words: "stub: the executor call was throttled"}
			continue
		}
		if err = world.Send.Invoke(ctx, payload); err == nil || ctx.Err() != nil {
			return nil
		}
		var tr *runner.BlockTransient
		if !errors.As(err, &tr) {
			return err
		}
	}
	return err
}

// waitToRetry sleeps the backoff before a retry; it stops the retries when the backoff would pass the deadline.
func waitToRetry(ctx context.Context, try int, deadline time.Time, res *sendResult) (bool, error) {
	if try == 0 {
		return false, nil
	}
	if world.Now().Add(SendBackoff[try-1]).After(deadline) {
		return true, nil
	}
	res.retried++
	if err := world.Send.Sleep(ctx, SendBackoff[try-1]); err != nil {
		return true, transient(err)
	}
	return false, nil
}

func readOutcomes(ctx context.Context, runID string, list []Unit, rows []int, decisions []arbiter.Decision, res *sendResult) (map[string]bool, error) {
	actions, err := world.Send.Actions.ListRunActions(ctx, runID)
	if err != nil {
		return nil, transient(err)
	}
	failed := map[string]bool{}
	byID := map[string]store.Action{}
	for j := range actions {
		a := actions[j]
		byID[a.ActionID] = a
	}
	reasons := map[string]string{}
	for _, d := range decisions {
		reasons[d.ActionID] = d.Full
	}
	for _, i := range rows {
		u := &list[i]
		a, ok := byID[u.ActionID]
		switch {
		case ok && a.Status == store.StatusExecuted:
			u.SendStatus, u.SentAt = SendDelivered, a.ExecutedAt.UTC().Format(time.RFC3339)
			res.sent++
		case ok && a.Status == store.StatusDeferred:
			u.SendStatus, u.DropReason = SendDeferred, cmp.Or(a.Reason, reasons[u.ActionID])
			res.deferred++
		case !ok && reasons[u.ActionID] != "":
			u.SendStatus, u.DropReason = SendDeferred, reasons[u.ActionID]
			res.deferred++
		default:
			u.SendStatus, u.DropReason = SendFailed, cmp.Or(a.Reason, "the executor did not report this action")
			res.failed++
			failed[u.ActionID] = ok && a.Status == store.StatusFailed
		}
	}
	return failed, nil
}

func finishLists(ctx context.Context, b *runner.BlockInput, list []Unit, res sendResult) (sendResult, []Unit, error) {
	var delivered, failed []Unit
	for j := range list {
		u := list[j]
		switch u.SendStatus {
		case SendDelivered:
			delivered = append(delivered, u)
		case SendFailed:
			failed = append(failed, u)
		}
	}
	var err error
	if res.delivered, err = writeUnits(ctx, b, "delivered", delivered); err != nil {
		return res, nil, err
	}
	if res.failedKey, err = writeUnits(ctx, b, "failed", failed); err != nil {
		return res, nil, err
	}
	return res, list, nil
}

// SentSince are the units a recipe delivered to in the days before day, from its delivered lists.
func sentSince(ctx context.Context, recipeID, day string, days int) (map[string]bool, error) {
	lists, err := world.Send.Lists.Lists(ctx, recipeID)
	if err != nil {
		return nil, err
	}
	end, err := time.Parse(time.DateOnly, day)
	if err != nil {
		return nil, permanent("the run day %q is not a date", day)
	}
	from := end.AddDate(0, 0, -days).Format(time.DateOnly)
	out := map[string]bool{}
	for j := range lists {
		l := lists[j]
		if l.Practice || l.DeliveredKey == "" || l.ListDate < from || l.ListDate > day {
			continue
		}
		var s Snapshot
		if err := world.Lake.GetJSON(ctx, l.DeliveredKey, &s); err != nil {
			return nil, err
		}
		for j := range s.Units {
			u := s.Units[j]
			out[u.Key] = true
		}
	}
	return out, nil
}
