package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"slices"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/plain"
)

const (
	OpStart   = "start"
	OpPrepare = "prepare"
	OpRun     = "run"
	OpCollect = "collect"
	OpPark    = "park"
	OpFinish  = "finish"
	OpTask    = "task"
	OpRelease = "release"

	KindLambda  = "lambda"
	KindGlue    = "glue"
	KindCarried = "carried"
	KindArm     = "arm"
	// KindCandidates is a train block that fits candidates in the state machine's Map, then runs its Glue judge step.
	KindCandidates = "candidates"

	StateWaitingApproval = "waiting for approval"
	StateWaitingAccept   = "waiting for accept"
)

type ObjectAPI interface {
	PutObject(ctx context.Context, in *s3.PutObjectInput, opts ...func(*s3.Options)) (*s3.PutObjectOutput, error)
	GetObject(ctx context.Context, in *s3.GetObjectInput, opts ...func(*s3.Options)) (*s3.GetObjectOutput, error)
}

type Secrets interface {
	Ensure(ctx context.Context, recipeID string) error
	Read(ctx context.Context, recipeID string) ([]byte, error)
}

type Handler struct {
	Kind    string
	Job     string
	USD     float64
	Minutes int
	Args    map[string]string
	Run     func(ctx context.Context, in *BlockInput) (Output, error)
	Collect func(ctx context.Context, in *BlockInput) (Output, error)
	// Candidates are the jobs a train block fits before its judge step; none means today's flow.
	Candidates func(ctx context.Context, in *BlockInput) (Plan, error)
}

// Plan is a train block's candidates, the total the preflight checks, and the extra judge step arguments.
type Plan struct {
	Candidates []CandidateTask
	JudgeArgs  map[string]string
	// Export is the Glue run that writes the training windows a SageMaker candidate reads, with its own arguments.
	Export     *Gate
	ExportArgs map[string]string
	// ExportSize is the Glue size of the export run, sized from the data it writes; nil keeps the job's defaults.
	ExportSize *ExportSize
}

// Export is the export Glue run of a candidates train block: its gate, its job arguments and its size.
type Export struct {
	Gate Gate              `json:"gate"`
	Args map[string]string `json:"args"`
	Size *ExportSize       `json:"size,omitempty"`
}

// ExportSize is the worker type, worker count and time limit of an export Glue run.
type ExportSize struct {
	WorkerType     string `json:"workerType"`
	Workers        int    `json:"workers"`
	TimeoutMinutes int    `json:"timeoutMinutes"`
}

// CandidateTask is one item of the candidate Map: the task that fits it, its gate kind and estimate, and its job.
type CandidateTask struct {
	ID       string         `json:"id"`
	Learner  string         `json:"learner"`
	Backend  string         `json:"backend"`
	Task     string         `json:"task"`
	GateKind string         `json:"gateKind"`
	USD      float64        `json:"usd"`
	Minutes  int            `json:"minutes"`
	Pool     string         `json:"pool,omitempty"`
	Step     string         `json:"step"`
	Job      map[string]any `json:"job,omitempty"`
	// Family is the recipe's family, kept on the item when a task replaces Job with the request it checked.
	Family string `json:"family,omitempty"`
}

// TaskFunc runs one Map task that is not a SageMaker integration: a fixture fit, a slot, a transform or an app call.
type TaskFunc func(ctx context.Context, t *TaskInput) (map[string]any, error)

// TaskInput is one Map task's request, with the runner's store and its writer for run outputs.
type TaskInput struct {
	Request
	runner *Runner
}

func (t *TaskInput) Store() *mr.Store { return t.runner.Store }

// Write puts one run output under the artifacts bucket.
func (t *TaskInput) Write(ctx context.Context, key string, body []byte) error {
	return t.runner.writeObject(ctx, key, body)
}

// Protected are the blocks Swap is never asked about: they run CEAP's own handler whatever the recipe says.
var Protected = []string{mr.BlockTrain, mr.BlockJudge, mr.BlockAccept, mr.BlockArm, mr.BlockStore, mr.BlockMonitor, mr.BlockFilter,
	mr.BlockMeasure, mr.BlockSetup, mr.BlockCompare, mr.BlockPromote}

type Deps struct {
	Store    *mr.Store
	Objects  ObjectAPI
	Bucket   string
	Secrets  Secrets
	Metrics  Metrics
	Stage    string
	Handlers map[string]Handler
	Tasks    map[string]TaskFunc
	Swap     func(ctx context.Context, in *BlockInput) (Handler, bool, error)
	Running  Executions
	Now      func() time.Time
}

type Runner struct{ Deps }

func New(d Deps) *Runner {
	if d.Now == nil {
		d.Now = time.Now
	}
	return &Runner{Deps: d}
}

type Request struct {
	Op         string            `json:"op"`
	Input      mr.FlowInput      `json:"input"`
	Block      string            `json:"block,omitempty"`
	Carry      map[string]string `json:"carry,omitempty"`
	RetryCount int               `json:"retryCount,omitempty"`
	Execution  string            `json:"execution,omitempty"`
	// ExecutionArn and End come with a release: the ended execution and the status it ended in.
	ExecutionArn string          `json:"executionArn,omitempty"`
	End          string          `json:"end,omitempty"`
	State        string          `json:"state,omitempty"`
	Error        json.RawMessage `json:"error,omitempty"`
	Task         string          `json:"task,omitempty"`
	Candidate    *CandidateTask  `json:"candidate,omitempty"`
}

type Gate struct {
	USD     float64 `json:"usd"`
	Minutes int     `json:"minutes"`
	Step    string  `json:"step"`
}

type Response struct {
	Input     mr.FlowInput      `json:"input"`
	Blocks    []string          `json:"blocks,omitempty"`
	Start     int               `json:"start"`
	Kind      string            `json:"kind,omitempty"`
	Gate      *Gate             `json:"gate,omitempty"`
	Job       string            `json:"job,omitempty"`
	Args      map[string]string `json:"args,omitempty"`
	OutputKey string            `json:"outputKey,omitempty"`
	Carry     map[string]string `json:"carry"`
	Waiting   string            `json:"waiting,omitempty"`
	Unit      string            `json:"unit,omitempty"`
	// Candidates and Preflight are set on a candidates train block: the Map items and the whole run's estimate.
	Candidates []CandidateTask `json:"candidates,omitempty"`
	Preflight  *Gate           `json:"preflight,omitempty"`
	Export     *Export         `json:"export,omitempty"`
	Result     map[string]any  `json:"result,omitempty"`
}

type BlockTransient struct{ Words string }

func (e *BlockTransient) Error() string { return "transient: " + e.Words }

// BlockPermanent is a block's worded error. Words may wrap raw text (an AWS call's error, a decoder's); Error scrubs
// it for the owner, and Handle writes the raw text to the stage's log first. Cause is the raw error behind words CEAP
// chose itself (classify's unexpected-error sentence), logged the same way.
type BlockPermanent struct {
	Words string
	Cause string
}

// RawText is the full text of the error as no owner sees it: its cause, or its words before the scrub.
func (e *BlockPermanent) RawText() string {
	if e.Cause != "" {
		return e.Cause
	}
	return e.Words
}

// Error is the block's worded error as it is stored and passed on, scrubbed of what only a log should hold, so a
// worded message that wraps an AWS call's error never carries its SDK text, keys or ids.
func (e *BlockPermanent) Error() string { return "permanent: " + plain.Scrub(e.Words) }

// ownErrors are CEAP's own errors, whose text is CEAP's words and may reach the owner.
var ownErrors = []error{mr.ErrOutputSchema, mr.ErrChain, mr.ErrNotFound, mr.ErrExists, mr.ErrMoved, mr.ErrBadMove, mr.ErrFollowUp,
	mr.ErrNotLive, mr.ErrPointer, mr.ErrExpired, mr.ErrNoSlot, mr.ErrNotParked, mr.ErrArchiveUnreadable, mr.ErrLabelShape, mr.ErrSlotTaken, mr.ErrNoTwin}

// Stopped is a permanent failure of CEAP's sentence and the error under it. The owner reads the sentence and CEAP's
// cause by kind; the error's own text is only the Cause, which goes to the step's log.
func Stopped(words string, err error) *BlockPermanent {
	said := CauseWords(err)
	if words != "" {
		said = words + ": " + said
	}
	return &BlockPermanent{Words: said, Cause: err.Error()}
}

// CauseWords is the owner's words for an error: a CEAP failure's own words, a CEAP error's text, or CEAP's plain
// cause by kind; never the text of an error CEAP did not write.
func CauseWords(err error) string {
	var p *BlockPermanent
	if errors.As(err, &p) {
		return p.Words
	}
	for _, e := range ownErrors {
		if errors.Is(err, e) {
			return e.Error()
		}
	}
	return plain.CauseWords(err.Error())
}

type RunRefused struct {
	Words string
	Cause string
}

func (e *RunRefused) Error() string { return e.Words }

type SlotsBusy struct{}

func (*SlotsBusy) Error() string { return mr.ErrNoSlot.Error() }

func (r *Runner) Handle(ctx context.Context, req Request) (Response, error) {
	resp, err := r.handle(ctx, req)
	logRaw(ctx, req, err)
	return resp, err
}

// markedWords is a failure's words as runs and blocks store them: a CEAP failure's marked words, or the mark and CEAP's
// cause by kind for any other error.
func markedWords(err error) string {
	var p *BlockPermanent
	if errors.As(err, &p) {
		return p.Error()
	}
	return "permanent: " + CauseWords(err)
}

// ownerWords is the one gate owner words pass before the runner stores them: CEAP's words when the sentence
// catalogue knows every fragment, else CEAP's generic sentence, with the original written to the log once.
func ownerWords(ctx context.Context, req Request, words string) string {
	guarded, replaced := plain.Guard(words, req.Block)
	if replaced {
		slog.ErrorContext(ctx, "owner words CEAP's catalogue does not know; the owner reads the generic sentence", "recipe", req.Input.RecipeID,
			"run", req.Input.RunID, "flow", req.Input.Flow, "block", req.Block, "op", req.Op, "error", words)
	}
	return guarded
}

// logCause writes a block job's own failure cause, which its output keeps apart from its words, to the step's log
// once, with the run, block and op.
func logCause(ctx context.Context, req Request, e *BlockError) {
	if e == nil || e.Cause == "" {
		return
	}
	slog.ErrorContext(ctx, "recipe block job failed; the owner reads it in words", "recipe", req.Input.RecipeID, "run", req.Input.RunID,
		"flow", req.Input.Flow, "block", req.Block, "op", req.Op, "error", e.Cause)
}

// logRaw writes, once per failed op, the full raw text of a block error whose owner words were scrubbed or chosen by
// CEAP, with the run and block, so "the stage's logs have the details" is always true.
func logRaw(ctx context.Context, req Request, err error) {
	var rr *RunRefused
	if errors.As(err, &rr) && rr.Cause != "" {
		slog.ErrorContext(ctx, "recipe run refused; the owner reads it in words", "recipe", req.Input.RecipeID, "run", req.Input.RunID,
			"flow", req.Input.Flow, "op", req.Op, "error", rr.Cause)
		return
	}
	var p *BlockPermanent
	if !errors.As(err, &p) {
		if err != nil && !errors.As(err, new(*SlotsBusy)) {
			slog.ErrorContext(ctx, "recipe op failed", "recipe", req.Input.RecipeID, "run", req.Input.RunID,
				"flow", req.Input.Flow, "block", req.Block, "op", req.Op, "error", err.Error())
		}
		return
	}
	raw := p.RawText()
	if p.Cause == "" && plain.Scrub(raw) == raw {
		return
	}
	slog.ErrorContext(ctx, "recipe block failed; the owner reads it in words", "recipe", req.Input.RecipeID, "run", req.Input.RunID,
		"flow", req.Input.Flow, "block", req.Block, "op", req.Op, "error", raw)
}

func (r *Runner) handle(ctx context.Context, req Request) (Response, error) {
	switch req.Op {
	case OpStart:
		return r.start(ctx, req)
	case OpPrepare:
		return r.prepare(ctx, req)
	case OpRun:
		return r.run(ctx, req)
	case OpCollect:
		return r.collect(ctx, req)
	case OpPark:
		return r.park(ctx, req)
	case OpFinish:
		return r.finish(ctx, req)
	case OpTask:
		return r.task(ctx, req)
	case OpRelease:
		return Response{}, r.release(ctx, req)
	}
	return Response{}, &BlockPermanent{Words: fmt.Sprintf("op %q is not a runner op", req.Op)}
}

func OutputKey(runID, block string) string {
	return fmt.Sprintf("executions/%s/%s/output.json", runID, block)
}

// ExportKey is where a block's export Glue run writes its output, beside the block's own output.
func ExportKey(runID, block string) string {
	return fmt.Sprintf("executions/%s/%s/export.json", runID, block)
}

func (r *Runner) recipe(ctx context.Context, in mr.FlowInput) (mr.Recipe, error) {
	v, err := r.Store.GetVersion(ctx, in.RecipeID, in.RecipeVersion)
	if err != nil {
		return mr.Recipe{}, err
	}
	return v.Recipe()
}

func (r *Runner) readObject(ctx context.Context, k string) ([]byte, error) {
	out, err := r.Objects.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(r.Bucket), Key: aws.String(k)})
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", k, err)
	}
	defer out.Body.Close()
	return io.ReadAll(out.Body)
}

func (r *Runner) writeObject(ctx context.Context, k string, body []byte) error {
	_, err := r.Objects.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String(r.Bucket), Key: aws.String(k), Body: bytes.NewReader(body), ContentType: aws.String("application/json")})
	if err != nil {
		return fmt.Errorf("write %s: %w", k, err)
	}
	return nil
}

func blocksOf(in mr.FlowInput) []string {
	if in.Mode == mr.ModeSingle && in.Block != "" {
		return []string{in.Block}
	}
	return mr.FlowBlocks(in.Flow, in.Mode)
}

func (r *Runner) handler(block string) (Handler, error) {
	h, ok := r.Handlers[block]
	if !ok {
		return Handler{}, &BlockPermanent{Words: "no code runs the " + block + " block"}
	}
	return h, nil
}

// pick is the handler of one block: what Swap gives for a block it swaps, else the block's own handler.
func (r *Runner) pick(ctx context.Context, bi *BlockInput) (Handler, error) {
	if r.Swap != nil && !slices.Contains(Protected, bi.Block) {
		h, ok, err := r.Swap(ctx, bi)
		if err != nil || ok {
			return h, err
		}
	}
	return r.handler(bi.Block)
}

func indexOf(blocks []string, block string) int {
	i := slices.Index(blocks, block)
	if i < 0 {
		return 0
	}
	return i
}

func AsLambdaError(err error) error {
	var t *BlockTransient
	var p *BlockPermanent
	var refused *RunRefused
	var busy *SlotsBusy
	switch {
	case err == nil:
		return nil
	case errors.As(err, &t):
		return t
	case errors.As(err, &p):
		return p
	case errors.As(err, &refused):
		return refused
	case errors.As(err, &busy):
		return busy
	}
	return &BlockTransient{Words: err.Error()}
}

func (r *Runner) task(ctx context.Context, req Request) (Response, error) {
	fn, ok := r.Tasks[req.Task]
	if !ok {
		return Response{}, &BlockPermanent{Words: fmt.Sprintf("no code runs the %q task", req.Task)}
	}
	out, err := fn(ctx, &TaskInput{Request: req, runner: r})
	return Response{Input: req.Input, Carry: copyCarry(req.Carry), Result: out}, err
}

// prepareCandidates turns a train block with candidates into the Map items, the preflight total and the judge step.
func (r *Runner) prepareCandidates(ctx context.Context, req Request, h Handler, resp Response) (Response, bool, error) {
	if h.Candidates == nil {
		return resp, false, nil
	}
	bi, err := r.blockInput(ctx, req)
	if err != nil {
		return resp, false, err
	}
	plan, err := h.Candidates(ctx, bi)
	if err != nil || len(plan.Candidates) == 0 {
		return resp, false, err
	}
	total, minutes := 0.0, 1
	for i := range plan.Candidates {
		total += plan.Candidates[i].USD
		minutes = max(minutes, plan.Candidates[i].Minutes)
	}
	if plan.Export != nil {
		args := r.glueArgs(req)
		maps.Copy(args, h.Args)
		maps.Copy(args, plan.ExportArgs)
		args["--output_key"] = ExportKey(req.Input.RunID, req.Block)
		resp.Export = &Export{Gate: *plan.Export, Args: args, Size: plan.ExportSize}
		total += plan.Export.USD
	}
	resp.Kind, resp.Candidates = KindCandidates, plan.Candidates
	resp.Preflight = &Gate{USD: total, Minutes: minutes, Step: "recipe " + req.Block + " candidates"}
	resp.Gate = &Gate{USD: h.USD, Minutes: max(h.Minutes, 1), Step: "recipe " + req.Block + " judge"}
	resp.Job, resp.Args = h.Job, r.glueArgs(req)
	maps.Copy(resp.Args, h.Args)
	maps.Copy(resp.Args, plan.JudgeArgs)
	return resp, true, nil
}
