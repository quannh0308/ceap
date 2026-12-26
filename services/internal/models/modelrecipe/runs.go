package modelrecipe

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/quannh0308/ceap/services/internal/platform/touch"
)

const (
	ModeRun      = "run"
	ModePractice = "practice"
	ModeTrial    = "trial"
	ModeSingle   = "single"

	TriggerSchedule = "schedule"
	TriggerManual   = "manual"
	TriggerEvent    = "event"

	RunRunning = "running"
	RunWaiting = "waiting"
	RunExpired = "expired"
	RunPassed  = "passed"
	RunFailed  = "failed"
	RunResumed = "resumed"
	RunStopped = "stopped"

	FlowSlots     = 4
	FailsToPause  = 3
	WaitDays      = 7
	SlotHoldHours = 12
	flowsKey      = "FLOWS"
	slotPrefix    = "SLOT#"
)

var (
	Modes      = []string{ModeRun, ModePractice, ModeTrial, ModeSingle}
	ErrNoSlot  = errors.New("all recipe flow slots are taken")
	ErrNotLive = errors.New("a score flow runs only on the live recipe version")
	ErrPointer = errors.New("the live model changed since this list was made; run it again")
	ErrExpired = errors.New("expired: no one approved in 7 days")
	// ownMark is the mark CEAP's own sentences carry in a run record, the one plain.Owned reads as CEAP's words.
	ownMark      = "permanent: "
	ErrNotParked = errors.New("the run is not waiting")
)

type Resume struct {
	RunID string `json:"runId" dynamodbav:"runId"`
	Block string `json:"block" dynamodbav:"block"`
}

type FlowInput struct {
	RecipeID      string    `json:"recipeId" dynamodbav:"recipeId"`
	Flow          string    `json:"flow" dynamodbav:"flow"`
	RecipeVersion int       `json:"recipeVersion" dynamodbav:"recipeVersion"`
	ModelVersion  int       `json:"modelVersion" dynamodbav:"modelVersion"`
	RunID         string    `json:"runId" dynamodbav:"runId"`
	RunDay        string    `json:"runDay" dynamodbav:"runDay"`
	Origin        string    `json:"origin,omitempty" dynamodbav:"origin,omitempty"`
	Mode          string    `json:"mode" dynamodbav:"mode"`
	Trigger       string    `json:"trigger" dynamodbav:"trigger"`
	Block         string    `json:"block,omitempty" dynamodbav:"block,omitempty"`
	Resume        *Resume   `json:"resume,omitempty" dynamodbav:"resume,omitempty"`
	Stub          *StubPlan `json:"stub,omitempty" dynamodbav:"stub,omitempty"`
}

type StubPlan struct {
	TransientFails map[string]int `json:"transientFails,omitempty" dynamodbav:"transientFails,omitempty"`
	Permanent      string         `json:"permanent,omitempty" dynamodbav:"permanent,omitempty"`
	UndeclaredRead string         `json:"undeclaredRead,omitempty" dynamodbav:"undeclaredRead,omitempty"`
}

type Approval struct {
	By string    `json:"by" dynamodbav:"by"`
	At time.Time `json:"at" dynamodbav:"at"`
}

type BlockState struct {
	State     string  `json:"state" dynamodbav:"state"`
	OutputKey string  `json:"outputKey,omitempty" dynamodbav:"outputKey,omitempty"`
	CostUSD   float64 `json:"costUsd" dynamodbav:"costUsd"`
	In        int64   `json:"in" dynamodbav:"in"`
	Out       int64   `json:"out" dynamodbav:"out"`
	Rejected  int64   `json:"rejected" dynamodbav:"rejected"`
	Sentence  string  `json:"sentence,omitempty" dynamodbav:"sentence,omitempty"`
	// Verdict is how a block's result compares with its baseline, from the block's own output: beat or lost.
	Verdict string `json:"verdict,omitempty" dynamodbav:"verdict,omitempty"`
	// Seconds is how long the block ran, from its output's start and end.
	Seconds int64 `json:"seconds,omitempty" dynamodbav:"seconds,omitempty"`
	// Ran is what ran the block and what its own output says, as the runner recorded it; older records have none.
	Ran *Ran `json:"ran,omitempty" dynamodbav:"ran,omitempty"`
}

// Ran is what ran one block and what its output said, kept in the run record so a page reads it without the output.
type Ran struct {
	// Kind and Resource name what ran the block: a Lambda function or a Glue job.
	Kind     string `json:"kind,omitempty" dynamodbav:"kind,omitempty"`
	Resource string `json:"resource,omitempty" dynamodbav:"resource,omitempty"`
	// Tables are the Athena tables the block wrote, by the output field that names them.
	Tables map[string]string `json:"tables,omitempty" dynamodbav:"tables,omitempty"`
	// Facts are the short scalar values of the block's own output data, such as sent, practice or decision.
	Facts map[string]string `json:"facts,omitempty" dynamodbav:"facts,omitempty"`
	// Reasons are the units the block set aside, by the reason key its output gives.
	Reasons map[string]int64 `json:"reasons,omitempty" dynamodbav:"reasons,omitempty"`
	// Touches are the AWS resources the block's own calls read and wrote, as the SDK recorded them.
	Touches []touch.Touch `json:"touches,omitempty" dynamodbav:"touches,omitempty"`
	// Logs are the console pages of the logs of jobs the block started, such as a failed training job's own stream.
	Logs []LogLink `json:"logs,omitempty" dynamodbav:"logs,omitempty"`
	// Backends are the backends the train block's candidates ran on, and Jobs their training jobs, as its output names
	// them, so a run that kept no model still says what trained it.
	Backends []string `json:"backends,omitempty" dynamodbav:"backends,omitempty"`
	Jobs     []string `json:"jobs,omitempty" dynamodbav:"jobs,omitempty"`
}

// LogLink is one job's log page: what the job was, in words, and the console link to its own log stream.
type LogLink struct {
	Label string `json:"label" dynamodbav:"label"`
	URL   string `json:"url" dynamodbav:"url"`
}

// LogsOf are the log pages a block's output names: each candidate that carries a logUrl.
func LogsOf(data map[string]any) []LogLink {
	found, _ := data["candidates"].([]any)
	var out []LogLink
	for _, c := range found {
		m, _ := c.(map[string]any)
		url, _ := m["logUrl"].(string)
		if !strings.HasPrefix(url, "https://") {
			continue
		}
		learner, _ := m["learner"].(string)
		backend, _ := m["backend"].(string)
		out = append(out, LogLink{Label: fmt.Sprintf("Logs of the %s job on %s", learner, backend), URL: url})
	}
	return out
}

// CandidatesRan are the distinct backends a block's candidates ran on and the names of their training jobs, in the
// order the output lists them.
func CandidatesRan(data map[string]any) (backends, jobs []string) {
	found, _ := data["candidates"].([]any)
	for _, c := range found {
		m, _ := c.(map[string]any)
		if b, _ := m["backend"].(string); b != "" && !slices.Contains(backends, b) {
			backends = append(backends, b)
		}
		if arn, _ := m["jobArn"].(string); strings.Contains(arn, "/") {
			_, job, _ := strings.Cut(arn, "/")
			jobs = append(jobs, job)
		}
	}
	return backends, jobs
}

// RanOf is what ran a block, empty for a record that does not say.
func (st BlockState) RanOf() Ran {
	if st.Ran == nil {
		return Ran{}
	}
	return *st.Ran
}

type Run struct {
	Flow         string                `json:"flow" dynamodbav:"flow"`
	RunID        string                `json:"runId" dynamodbav:"runId"`
	State        string                `json:"state" dynamodbav:"state"`
	Input        FlowInput             `json:"input" dynamodbav:"input"`
	Blocks       map[string]BlockState `json:"blocks" dynamodbav:"blocks"`
	WaitingBlock string                `json:"waitingBlock,omitempty" dynamodbav:"waitingBlock,omitempty"`
	WaitExpires  *time.Time            `json:"waitExpires,omitempty" dynamodbav:"waitExpires,omitempty"`
	Pointer      Pointer               `json:"pointer" dynamodbav:"pointer"`
	Error        string                `json:"error,omitempty" dynamodbav:"error,omitempty"`
	Approval     *Approval             `json:"approval,omitempty" dynamodbav:"approval,omitempty"`
	StartedAt    time.Time             `json:"startedAt" dynamodbav:"startedAt"`
	EndedAt      *time.Time            `json:"endedAt,omitempty" dynamodbav:"endedAt,omitempty"`
	// WorkedBefore is how long the runs this one resumed worked before they parked; Runs fills it.
	WorkedBefore time.Duration `json:"-" dynamodbav:"-"`
}

// TrainedVersion is the model version a train run trains, as its data block recorded it, or 0 when the record does
// not say.
func (r *Run) TrainedVersion() int {
	n, _ := strconv.Atoi(r.Blocks[BlockData].RanOf().Facts["newModel"])
	return n
}

// Worked is how long a finished run worked, with the time its resumed runs worked before they parked, and without
// the wait for a person.
func (r *Run) Worked() time.Duration {
	if r.EndedAt == nil {
		return r.WorkedBefore
	}
	return r.EndedAt.Sub(r.StartedAt) + r.WorkedBefore
}

// parkedWork is how long a run worked before it parked to wait for a person: ParkRun sets its wait to end WaitDays
// after it parked.
func parkedWork(r *Run) time.Duration {
	if r.WaitExpires == nil {
		return 0
	}
	return max(0, r.WaitExpires.Add(-WaitDays*24*time.Hour).Sub(r.StartedAt))
}

// joinResumed gives each carried block of a resumed run the record of the run it resumed, so a block carried after an
// Accept still reads its result, counts and cost, and the run knows how long its earlier part worked. A run CEAP did
// not read is looked up once.
func (s *Store) joinResumed(ctx context.Context, recipeID string, runs []Run) {
	byID := map[string]*Run{}
	for i := range runs {
		byID[runs[i].RunID] = &runs[i]
	}
	var join func(r *Run, depth int)
	join = func(r *Run, depth int) {
		if r.Input.Resume == nil || depth > 8 {
			return
		}
		from := s.resumedFrom(ctx, recipeID, r, byID)
		if from == nil {
			return
		}
		join(from, depth+1)
		r.WorkedBefore = from.WorkedBefore + parkedWork(from)
		carryRecords(r, from)
	}
	for i := range runs {
		join(&runs[i], 0)
	}
}

// resumedFrom is the run r resumed, from the runs already read or read once.
func (s *Store) resumedFrom(ctx context.Context, recipeID string, r *Run, byID map[string]*Run) *Run {
	id := r.Input.Resume.RunID
	if from, ok := byID[id]; ok {
		return from
	}
	got, err := s.GetRun(ctx, recipeID, r.Flow, id)
	if err != nil {
		return nil
	}
	byID[id] = &got
	return &got
}

// carryRecords gives each bare carried block of r the record of the same block in the run it resumed.
func carryRecords(r, from *Run) {
	for b, st := range r.Blocks {
		if src, ok := from.Blocks[b]; ok && st.State == "carried" && st.Sentence == "" {
			src.State, src.OutputKey = st.State, st.OutputKey
			r.Blocks[b] = src
		}
	}
}

func runKey(flow, runID string) string { return RunPrefix + flow + "#" + runID }

func (s *Store) StartRun(ctx context.Context, in FlowInput, live Pointer) (Run, error) {
	r := Run{Flow: in.Flow, RunID: in.RunID, State: RunRunning, Input: in, Blocks: map[string]BlockState{}, Pointer: live, StartedAt: s.Now().UTC()}
	return r, s.putNew(ctx, RecipePrefix+in.RecipeID, runKey(in.Flow, in.RunID), r)
}

func (s *Store) GetRun(ctx context.Context, recipeID, flow, runID string) (Run, error) {
	var r Run
	err := s.get(ctx, RecipePrefix+recipeID, runKey(flow, runID), &r)
	return r, err
}

// JoinedRun is one run with its carried blocks filled from the runs it resumed, as Runs gives them.
func (s *Store) JoinedRun(ctx context.Context, recipeID, flow, runID string) (Run, error) {
	r, err := s.GetRun(ctx, recipeID, flow, runID)
	if err != nil {
		return r, err
	}
	runs := []Run{r}
	s.joinResumed(ctx, recipeID, runs)
	return runs[0], nil
}

func (s *Store) Runs(ctx context.Context, recipeID string, limit int32) ([]Run, error) {
	items, err := s.query(ctx, RecipePrefix+recipeID, RunPrefix, false, limit)
	if err != nil {
		return nil, err
	}
	var out []Run
	if err := attributevalue.UnmarshalListOfMaps(items, &out); err != nil {
		return nil, err
	}
	s.joinResumed(ctx, recipeID, out)
	return out, nil
}

func (s *Store) update(ctx context.Context, pk, sk, expr string, names map[string]string, values map[string]any) error {
	vals, err := attributevalue.MarshalMap(values)
	if err != nil {
		return fmt.Errorf("encode %s/%s: %w", pk, sk, err)
	}
	in := &dynamodb.UpdateItemInput{TableName: aws.String(s.table), Key: key(pk, sk), UpdateExpression: aws.String(expr), ExpressionAttributeValues: vals}
	if len(names) > 0 {
		in.ExpressionAttributeNames = names
	}
	if _, err := s.db.UpdateItem(ctx, in); err != nil {
		return fmt.Errorf("update %s/%s: %w", pk, sk, err)
	}
	return nil
}

func (s *Store) SetBlock(ctx context.Context, in FlowInput, block string, st BlockState) error {
	return s.update(ctx, RecipePrefix+in.RecipeID, runKey(in.Flow, in.RunID), "SET blocks.#b = :s", map[string]string{"#b": block}, map[string]any{":s": st})
}

func (s *Store) ParkRun(ctx context.Context, in FlowInput, block string) (time.Time, error) {
	expires := s.Now().UTC().Add(WaitDays * 24 * time.Hour)
	err := s.update(ctx, RecipePrefix+in.RecipeID, runKey(in.Flow, in.RunID), "SET #s = :s, waitingBlock = :b, waitExpires = :e",
		map[string]string{"#s": "state"}, map[string]any{":s": RunWaiting, ":b": block, ":e": expires})
	return expires, err
}

func (s *Store) FinishRun(ctx context.Context, in FlowInput, state, reason string) error {
	return s.update(ctx, RecipePrefix+in.RecipeID, runKey(in.Flow, in.RunID), "SET #s = :s, #e = :e, endedAt = :t",
		map[string]string{"#s": "state", "#e": "error"}, map[string]any{":s": state, ":e": reason, ":t": s.Now().UTC()})
}

// StopRun ends a run whose flow stopped without its own Finish (aborted, timed out, or failed outside a block), only
// while the record still says running, so a run that finished or parked keeps what it said.
func (s *Store) StopRun(ctx context.Context, in FlowInput, state, reason string) error {
	vals, err := attributevalue.MarshalMap(map[string]any{":s": state, ":e": reason, ":t": s.Now().UTC(), ":running": RunRunning})
	if err != nil {
		return fmt.Errorf("encode the stop of %s: %w", in.RunID, err)
	}
	_, err = s.db.UpdateItem(ctx, &dynamodb.UpdateItemInput{TableName: aws.String(s.table), Key: key(RecipePrefix+in.RecipeID, runKey(in.Flow, in.RunID)),
		UpdateExpression: aws.String("SET #s = :s, #e = :e, endedAt = :t"), ConditionExpression: aws.String("#s = :running"),
		ExpressionAttributeNames: map[string]string{"#s": "state", "#e": "error"}, ExpressionAttributeValues: vals})
	var done *types.ConditionalCheckFailedException
	if errors.As(err, &done) {
		return nil
	}
	return err
}

func (s *Store) ResumeInput(ctx context.Context, recipeID, flow, runID, newRunID string) (FlowInput, error) {
	run, err := s.GetRun(ctx, recipeID, flow, runID)
	if err != nil {
		return FlowInput{}, err
	}
	if run.State != RunWaiting {
		return FlowInput{}, fmt.Errorf("%w: it is %s", ErrNotParked, run.State)
	}
	if run.WaitExpires != nil && s.Now().After(*run.WaitExpires) {
		return FlowInput{}, errors.Join(ErrExpired, s.FinishRun(ctx, run.Input, RunExpired, ownMark+"No one approved this run in 7 days, so it expired."))
	}
	live, err := s.GetLive(ctx, recipeID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return FlowInput{}, err
	}
	if (Pointer{live.RecipeVersion, live.Champion.Version}) != run.Pointer {
		return FlowInput{}, ErrPointer
	}
	in := run.Input
	in.RunID, in.Trigger, in.Resume = newRunID, TriggerManual, &Resume{RunID: runID, Block: run.WaitingBlock}
	return in, s.FinishRun(ctx, run.Input, RunResumed, ownMark+"resumed as "+newRunID)
}

func (s *Store) ApproveRun(ctx context.Context, recipeID, flow, runID, by string) error {
	run, err := s.GetRun(ctx, recipeID, flow, runID)
	if err != nil {
		return err
	}
	if run.State != RunWaiting {
		return fmt.Errorf("%w: it is %s", ErrNotParked, run.State)
	}
	return s.update(ctx, RecipePrefix+recipeID, runKey(flow, runID), "SET approval = :a", nil, map[string]any{":a": Approval{By: by, At: s.Now().UTC()}})
}

type Fails struct {
	Count  int  `json:"count" dynamodbav:"count"`
	Paused bool `json:"paused" dynamodbav:"paused"`
}

func (s *Store) GetFails(ctx context.Context, recipeID, flow string) (Fails, error) {
	var f Fails
	err := s.get(ctx, RecipePrefix+recipeID, FailsPrefix+flow, &f)
	if errors.Is(err, ErrNotFound) {
		return Fails{}, nil
	}
	return f, err
}

func (s *Store) CountFailure(ctx context.Context, recipeID, flow string) (Fails, error) {
	f, err := s.GetFails(ctx, recipeID, flow)
	if err != nil {
		return Fails{}, err
	}
	f.Count++
	f.Paused = f.Paused || f.Count >= FailsToPause
	return f, s.update(ctx, RecipePrefix+recipeID, FailsPrefix+flow, "SET #c = :c, paused = :p", map[string]string{"#c": "count"}, map[string]any{":c": f.Count, ":p": f.Paused})
}

func (s *Store) ClearFailures(ctx context.Context, recipeID, flow string) error {
	return s.update(ctx, RecipePrefix+recipeID, FailsPrefix+flow, "SET #c = :c, paused = :p", map[string]string{"#c": "count"}, map[string]any{":c": 0, ":p": false})
}

type slotItem struct {
	Holder    string `dynamodbav:"holder"`
	RecipeID  string `dynamodbav:"recipeId"`
	Flow      string `dynamodbav:"flow,omitempty"`
	ExpiresAt int64  `dynamodbav:"expiresAt"`
}

// HeldSlot is one flow slot inside its hold: its number, the execution that holds it and that execution's flow.
type HeldSlot struct {
	N      int
	Holder string
	Flow   string
}

func (s *Store) ClaimSlot(ctx context.Context, execution, recipeID, flow string) (int, error) {
	now := s.Now().Unix()
	for n := 1; n <= FlowSlots; n++ {
		item, err := attributevalue.MarshalMap(slotItem{Holder: execution, RecipeID: recipeID, Flow: flow, ExpiresAt: now + SlotHoldHours*3600})
		if err != nil {
			return 0, fmt.Errorf("encode a flow slot: %w", err)
		}
		item["pk"], item["sk"] = &types.AttributeValueMemberS{Value: flowsKey}, &types.AttributeValueMemberS{Value: slotPrefix + strconv.Itoa(n)}
		_, err = s.db.PutItem(ctx, &dynamodb.PutItemInput{TableName: aws.String(s.table), Item: item,
			ConditionExpression:       aws.String("attribute_not_exists(sk) OR expiresAt < :now OR holder = :me"),
			ExpressionAttributeValues: map[string]types.AttributeValue{":now": &types.AttributeValueMemberN{Value: strconv.FormatInt(now, 10)}, ":me": &types.AttributeValueMemberS{Value: execution}}})
		var taken *types.ConditionalCheckFailedException
		if errors.As(err, &taken) {
			continue
		}
		if err != nil {
			return 0, fmt.Errorf("claim flow slot %d: %w", n, err)
		}
		return n, nil
	}
	return 0, ErrNoSlot
}

func (s *Store) ReleaseSlot(ctx context.Context, execution string) error {
	for n := 1; n <= FlowSlots; n++ {
		_, err := s.db.DeleteItem(ctx, &dynamodb.DeleteItemInput{TableName: aws.String(s.table), Key: key(flowsKey, slotPrefix+strconv.Itoa(n)),
			ConditionExpression: aws.String("holder = :me"), ExpressionAttributeValues: map[string]types.AttributeValue{":me": &types.AttributeValueMemberS{Value: execution}}})
		var other *types.ConditionalCheckFailedException
		if err != nil && !errors.As(err, &other) {
			return fmt.Errorf("release flow slot %d: %w", n, err)
		}
	}
	return nil
}

func (s *Store) Slots(ctx context.Context) (map[int]string, error) {
	held, err := s.HeldSlots(ctx)
	out := map[int]string{}
	for _, h := range held {
		out[h.N] = h.Holder
	}
	return out, err
}

func (s *Store) HeldSlots(ctx context.Context) ([]HeldSlot, error) {
	items, err := s.query(ctx, flowsKey, slotPrefix, true, 0)
	if err != nil {
		return nil, err
	}
	now := s.Now().Unix()
	var out []HeldSlot
	for _, it := range items {
		var sl slotItem
		if err := attributevalue.UnmarshalMap(it, &sl); err != nil {
			return nil, fmt.Errorf("decode a flow slot: %w", err)
		}
		if sl.ExpiresAt >= now {
			out = append(out, HeldSlot{N: parseSuffix(str(it["sk"]), slotPrefix), Holder: sl.Holder, Flow: sl.Flow})
		}
	}
	return out, nil
}

// ReclaimSlot frees slot n only while the given holder still has it, so a slot another flow took meanwhile stays taken.
func (s *Store) ReclaimSlot(ctx context.Context, n int, holder string) error {
	_, err := s.db.DeleteItem(ctx, &dynamodb.DeleteItemInput{TableName: aws.String(s.table), Key: key(flowsKey, slotPrefix+strconv.Itoa(n)),
		ConditionExpression: aws.String("holder = :me"), ExpressionAttributeValues: map[string]types.AttributeValue{":me": &types.AttributeValueMemberS{Value: holder}}})
	var other *types.ConditionalCheckFailedException
	if errors.As(err, &other) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("reclaim flow slot %d: %w", n, err)
	}
	return nil
}

func str(av types.AttributeValue) string {
	if s, ok := av.(*types.AttributeValueMemberS); ok {
		return s.Value
	}
	return ""
}
