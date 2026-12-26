package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/aws/smithy-go"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/plain"
	"github.com/quannh0308/ceap/services/internal/platform/touch"
)

type Counts struct {
	In       int64 `json:"in"`
	Out      int64 `json:"out"`
	Rejected int64 `json:"rejected"`
}

type Output struct {
	State      string           `json:"state"`
	Counts     Counts           `json:"counts"`
	Sentence   string           `json:"sentence"`
	Data       map[string]any   `json:"data"`
	CostUSD    float64          `json:"costUsd"`
	RejectedBy map[string]int64 `json:"-"`
}

// BlockError is a failed block's error in its output: CEAP's words, and apart from them the cause, the text under
// the words, which only the step's log shows.
type BlockError struct {
	Kind  string `json:"kind"`
	Words string `json:"words"`
	Cause string `json:"cause,omitempty"`
}

type Envelope struct {
	Contract      string            `json:"contract"`
	RecipeID      string            `json:"recipeId"`
	RecipeVersion int               `json:"recipeVersion"`
	ModelVersion  int               `json:"modelVersion"`
	Block         string            `json:"block"`
	BlockVersion  int               `json:"blockVersion"`
	Source        string            `json:"source"`
	RunID         string            `json:"runId"`
	StartedAt     string            `json:"startedAt"`
	EndedAt       string            `json:"endedAt"`
	CostUSD       float64           `json:"costUsd"`
	State         string            `json:"state"`
	Counts        Counts            `json:"counts"`
	Error         *BlockError       `json:"error"`
	Carry         map[string]string `json:"carry"`
	Sentence      string            `json:"sentence"`
	Data          map[string]any    `json:"data"`
}

type BlockInput struct {
	Flow       mr.FlowInput
	Recipe     mr.Recipe
	Block      string
	Version    mr.Block
	Main       *Envelope
	Carry      map[string]string
	RetryCount int
	runner     *Runner
	ctx        context.Context
}

func (b *BlockInput) Side(name string) (any, error) {
	c, _ := mr.ContractOf(b.Block)
	s, ok := c.Side(name)
	if !ok {
		return nil, &BlockPermanent{Words: fmt.Sprintf("undeclared read: the %s block declares no side input %s", b.Block, name)}
	}
	return b.runner.resolve(b.ctx, b, s)
}

func (r *Runner) prepare(ctx context.Context, req Request) (Response, error) {
	resp := Response{Input: req.Input, Carry: copyCarry(req.Carry)}
	if k, ok, err := r.carried(ctx, req); err != nil || ok {
		resp.Kind, resp.OutputKey = KindCarried, k
		resp.Carry[req.Block] = k
		return resp, err
	}
	h, err := r.handler(req.Block)
	if r.Swap != nil && !slices.Contains(Protected, req.Block) {
		bi, berr := r.blockInput(ctx, req)
		if berr != nil {
			return Response{}, berr
		}
		h, err = r.pick(ctx, bi)
	}
	if err != nil {
		return Response{}, err
	}
	resp.Kind = h.Kind
	if h.Kind == KindGlue && h.USD <= 0 {
		return Response{}, &BlockPermanent{Words: "a Glue block names its largest cost, so the gate can reserve it"}
	}
	if h.USD > 0 {
		resp.Gate = &Gate{USD: h.USD, Minutes: max(h.Minutes, 1), Step: "recipe " + req.Block}
	}
	if c, ok, err := r.prepareCandidates(ctx, req, h, resp); ok || err != nil {
		return c, err
	}
	if h.Kind == KindGlue {
		resp.Job, resp.Args = h.Job, r.glueArgs(req)
		maps.Copy(resp.Args, h.Args)
	}
	return resp, nil
}

func (r *Runner) carried(ctx context.Context, req Request) (key string, ok bool, err error) {
	res := req.Input.Resume
	if res == nil {
		return "", false, nil
	}
	blocks := blocksOf(req.Input)
	if slices.Index(blocks, req.Block) >= indexOf(blocks, res.Block) {
		return "", false, nil
	}
	key = OutputKey(res.RunID, req.Block)
	err = r.Store.SetBlock(ctx, req.Input, req.Block, mr.BlockState{State: KindCarried, OutputKey: key})
	return key, true, err
}

func (r *Runner) glueArgs(req Request) map[string]string {
	in, _ := json.Marshal(req.Input)
	carry, _ := json.Marshal(req.Carry)
	return map[string]string{"--flow_input": string(in), "--block": req.Block, "--carry": string(carry), "--output_key": OutputKey(req.Input.RunID, req.Block)}
}

func copyCarry(c map[string]string) map[string]string {
	out := map[string]string{}
	maps.Copy(out, c)
	return out
}

func (r *Runner) run(ctx context.Context, req Request) (Response, error) {
	ctx, rec := touch.Start(ctx)
	started := r.Now().UTC()
	bi, err := r.blockInput(ctx, req)
	if err != nil {
		return Response{}, r.fail(ctx, req, bi, started, err, ranBy(Handler{Kind: KindLambda}, rec))
	}
	h, err := r.pick(ctx, bi)
	if err != nil {
		return Response{}, r.fail(ctx, req, bi, started, err, ranBy(Handler{Kind: KindLambda}, rec))
	}
	out, err := h.Run(ctx, bi)
	if err != nil {
		return Response{}, r.fail(ctx, req, bi, started, err, ranBy(h, rec))
	}
	return r.write(ctx, req, bi, out, started, ranBy(h, rec))
}

// write turns a block's output into its envelope, checks it against the block's contract and settles it.
func (r *Runner) write(ctx context.Context, req Request, bi *BlockInput, out Output, started time.Time, by ranOn) (Response, error) {
	word := ""
	if waiting(out.State) {
		word, out.State = out.State, "waiting"
	}
	env := r.envelope(bi, out, started)
	raw, err := json.Marshal(env)
	if err != nil {
		return Response{}, err
	}
	if err := mr.ValidateOutput(req.Block, raw); err != nil {
		return Response{}, r.fail(ctx, req, bi, started, Stopped("", err), by)
	}
	resp, err := r.settle(ctx, req, env, raw, out.RejectedBy, by)
	resp.Waiting = word
	return resp, err
}

func (r *Runner) blockInput(ctx context.Context, req Request) (*BlockInput, error) {
	rec, err := r.recipe(ctx, req.Input)
	if err != nil {
		return nil, Stopped("the recipe cannot be read", err)
	}
	bi := &BlockInput{Flow: req.Input, Recipe: rec, Block: req.Block, Version: rec.Blocks[req.Block], Carry: copyCarry(req.Carry), RetryCount: req.RetryCount, runner: r, ctx: ctx}
	if bi.Version.Source == "" {
		bi.Version = mr.Block{Source: mr.SourceDefault, Version: 1}
	}
	blocks := blocksOf(req.Input)
	i := slices.Index(blocks, req.Block)
	if i <= 0 {
		return bi, nil
	}
	prev := blocks[i-1]
	k, ok := req.Carry[prev]
	if !ok {
		return bi, &BlockPermanent{Words: fmt.Sprintf("the %s block has no output of %s to read", req.Block, prev)}
	}
	raw, err := r.readObject(ctx, k)
	if err != nil {
		return bi, classify(err)
	}
	var main Envelope
	if err := json.Unmarshal(raw, &main); err != nil {
		return bi, &BlockPermanent{Words: "the main input is not JSON", Cause: err.Error()}
	}
	bi.Main = &main
	return bi, nil
}

func (r *Runner) envelope(bi *BlockInput, out Output, started time.Time) Envelope {
	c, _ := mr.ContractOf(bi.Block)
	switch {
	case out.State == "" && plain.CheckedNothing(out.Sentence):
		out.State = mr.RunSkipped
	case out.State == "":
		out.State = mr.RunPassed
	}
	if out.Data == nil {
		out.Data = map[string]any{}
	}
	return Envelope{Contract: c.Contract, RecipeID: bi.Flow.RecipeID, RecipeVersion: bi.Flow.RecipeVersion, ModelVersion: bi.Flow.ModelVersion,
		Block: bi.Block, BlockVersion: bi.Version.Version, Source: bi.Version.Source, RunID: bi.Flow.RunID,
		StartedAt: started.Format(time.RFC3339), EndedAt: r.Now().UTC().Format(time.RFC3339), CostUSD: out.CostUSD, State: out.State,
		Counts: out.Counts, Carry: copyCarry(bi.Carry), Sentence: out.Sentence, Data: out.Data}
}

func (r *Runner) settle(ctx context.Context, req Request, env Envelope, raw []byte, rejected map[string]int64, by ranOn) (Response, error) {
	k := OutputKey(req.Input.RunID, req.Block)
	if err := r.writeObject(ctx, k, raw); err != nil {
		return Response{}, classify(err)
	}
	sentence := env.Sentence
	if env.State == mr.RunFailed || env.Error != nil {
		sentence = ownerWords(ctx, req, sentence)
	}
	st := mr.BlockState{State: env.State, OutputKey: k, CostUSD: env.CostUSD, In: env.Counts.In, Out: env.Counts.Out, Rejected: env.Counts.Rejected, Sentence: sentence,
		Seconds: envelopeSeconds(env)}
	st.Verdict = mr.VerdictOf(env.Data)
	ran := mr.Ran{Kind: by.kind, Resource: by.resource, Reasons: reasonsOf(rejected, env.Data), Touches: by.rec.List()}
	ran.Tables, ran.Facts = outputRecord(env.Data)
	ran.Logs = mr.LogsOf(env.Data)
	ran.Backends, ran.Jobs = mr.CandidatesRan(env.Data)
	st.Ran = &ran
	if err := r.Store.SetBlock(ctx, req.Input, req.Block, st); err != nil {
		return Response{}, err
	}
	resp := Response{Input: req.Input, OutputKey: k, Carry: copyCarry(req.Carry)}
	resp.Carry[req.Block] = k
	return resp, r.publishBlock(ctx, req.Input.RecipeID, req.Block, env, rejected, false)
}

// envelopeSeconds is how long a block ran, from its output's start and end times.
func envelopeSeconds(env Envelope) int64 {
	start, err1 := time.Parse(time.RFC3339, env.StartedAt)
	end, err2 := time.Parse(time.RFC3339, env.EndedAt)
	if err1 != nil || err2 != nil || end.Before(start) {
		return 0
	}
	return int64(end.Sub(start).Seconds())
}

func waiting(state string) bool { return state == StateWaitingApproval || state == StateWaitingAccept }

func (r *Runner) collect(ctx context.Context, req Request) (Response, error) {
	ctx, rec := touch.Start(ctx)
	if r.Swap != nil && !slices.Contains(Protected, req.Block) {
		if resp, ok, err := r.collectSwapped(ctx, req, rec); ok || err != nil {
			return resp, err
		}
	}
	k := OutputKey(req.Input.RunID, req.Block)
	raw, err := r.readObject(ctx, k)
	if err != nil {
		return Response{}, Stopped("the block job wrote no output", err)
	}
	if err := mr.ValidateOutput(req.Block, raw); err != nil {
		return Response{}, Stopped("", err)
	}
	var env Envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return Response{}, &BlockPermanent{Words: "the block job's output is not JSON", Cause: err.Error()}
	}
	logCause(ctx, req, env.Error)
	h, _ := r.handler(req.Block)
	return r.settle(ctx, req, env, raw, nil, ranBy(h, rec))
}

// collectSwapped runs the Collect of a swapped Glue block: its own check of what the job wrote, then the block's envelope.
func (r *Runner) collectSwapped(ctx context.Context, req Request, rec *touch.Recorder) (Response, bool, error) {
	started := r.Now().UTC()
	bi, err := r.blockInput(ctx, req)
	if err != nil {
		return Response{}, true, r.fail(ctx, req, bi, started, err, ranBy(Handler{Kind: KindLambda}, rec))
	}
	h, err := r.pick(ctx, bi)
	if err != nil {
		return Response{}, true, r.fail(ctx, req, bi, started, err, ranBy(Handler{Kind: KindLambda}, rec))
	}
	if h.Collect == nil {
		return Response{}, false, nil
	}
	out, err := h.Collect(ctx, bi)
	if err != nil {
		return Response{}, true, r.fail(ctx, req, bi, started, err, ranBy(h, rec))
	}
	resp, err := r.write(ctx, req, bi, out, started, ranBy(h, rec))
	return resp, true, err
}

func (r *Runner) fail(ctx context.Context, req Request, bi *BlockInput, started time.Time, cause error, by ranOn) error {
	err := classify(cause)
	var t *BlockTransient
	if errors.As(err, &t) {
		return t
	}
	words := ownerWords(ctx, req, markedWords(err))
	if bi != nil {
		env := r.envelope(bi, Output{State: mr.RunFailed}, started)
		env.Error = &BlockError{Kind: "permanent", Words: words}
		if raw, e := json.Marshal(env); e == nil {
			_ = r.writeObject(ctx, OutputKey(req.Input.RunID, req.Block), raw)
		}
	}
	st := mr.BlockState{State: mr.RunFailed, Sentence: words}
	if touches := by.rec.List(); by.kind != "" || len(touches) > 0 {
		st.Ran = &mr.Ran{Kind: by.kind, Resource: by.resource, Touches: touches}
	}
	_ = r.Store.SetBlock(ctx, req.Input, req.Block, st)
	_ = r.publishBlock(ctx, req.Input.RecipeID, req.Block, Envelope{}, nil, true)
	return err
}

func classify(err error) error {
	var t *BlockTransient
	var p *BlockPermanent
	if errors.As(err, &t) || errors.As(err, &p) {
		return err
	}
	var api smithy.APIError
	if errors.As(err, &api) {
		switch api.ErrorCode() {
		case "ThrottlingException", "Throttling", "SlowDown", "ServiceUnavailable", "InternalError", "ConcurrentRunsExceededException", "RequestLimitExceeded":
			return &BlockTransient{Words: err.Error()}
		}
	}
	return &BlockPermanent{Words: plain.UnexpectedWords(""), Cause: err.Error()}
}

// Store is the recipe store of the runner that runs this block.
func (b *BlockInput) Store() *mr.Store {
	if b.runner == nil {
		return nil
	}
	return b.runner.Store
}
