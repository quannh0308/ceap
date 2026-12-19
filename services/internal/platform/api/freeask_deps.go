package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime/types"

	"github.com/quannh0308/ceap/services/internal/platform/athenarun"
	"github.com/quannh0308/ceap/services/internal/platform/llm"
	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/understand/askceap"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

const (
	answerPrefix  = "ANSWER#"
	askPrefix     = "ASK#"
	planAnsPrefix = "PLANANS#"
	heavyPrefix   = "HEAVY#"
	heavySK       = "RESULT"
	askTimeout    = 5 * time.Minute
	spendTries    = 4
	modelTries    = 3
)

// FreeAskDeps are what a free ask needs besides the server's own stores: the model, Athena, the heavy query runner
// and the knowledge base. A stage with no model answers no free ask.
type FreeAskDeps struct {
	Model     askceap.Model
	Words     askceap.Model
	Athena    athenarun.Runner
	Workgroup string
	Catalog   string
	Heavy     HeavyInvoker
	Knowledge askceap.Knowledge
	Refresh   RefreshStarter
}

// HeavyInvoker starts the heavy query runner without waiting.
type HeavyInvoker interface {
	InvokeHeavy(ctx context.Context, payload []byte) error
}

// RefreshStarter starts the knowledge base refresh of a family version without waiting.
type RefreshStarter interface {
	StartRefresh(ctx context.Context, family string) error
}

// freeAskRunner runs cube queries in the default workgroup and base-table queries through the heavy query runner.
type freeAskRunner struct {
	d     *FreeAskDeps
	blobs home.BlobStore
	newID func() string
}

func (r freeAskRunner) Start(ctx context.Context, j askceap.Job) (string, error) {
	if !j.Heavy {
		return r.d.Athena.Start(ctx, athenarun.Query{SQL: j.SQL, Workgroup: r.d.Workgroup, Catalog: r.d.Catalog, Database: "ceap"})
	}
	if r.d.Heavy == nil {
		return "", errors.New("this stage has no heavy query runner")
	}
	id := heavyPrefix + r.newID()
	payload, err := json.Marshal(map[string]any{"unit": j.Unit, "sql": j.SQL, "bytes": max(j.Bytes, askceap.MinScanBytes), "step": "free_ask",
		"kind": org.KindAthena, "resultPk": id, "resultSk": heavySK})
	if err != nil {
		return "", err
	}
	return id, r.d.Heavy.InvokeHeavy(ctx, payload)
}

type heavyResult struct {
	Error   string     `json:"error"`
	Rows    [][]string `json:"rows"`
	Scanned int64      `json:"scannedBytes"`
}

func (r freeAskRunner) Poll(ctx context.Context, id string) (rows [][]string, scanned int64, done bool, err error) {
	if !strings.HasPrefix(id, heavyPrefix) {
		res, done, err := r.d.Athena.Read(ctx, id)
		if err != nil || !done {
			return nil, 0, done, err
		}
		return athenarun.Strings(res.Rows), res.Scanned, true, nil
	}
	body, found, err := r.blobs.GetBlob(ctx, id, heavySK)
	if err != nil || !found {
		return nil, 0, false, err
	}
	var h heavyResult
	if err := json.Unmarshal(body, &h); err != nil {
		return nil, 0, true, fmt.Errorf("read the heavy result %s: %w", id, err)
	}
	if h.Error != "" {
		return nil, 0, true, fmt.Errorf("heavy query %s: %s", id, h.Error)
	}
	return h.Rows, h.Scanned, true, nil
}

// freeAskStore keeps answers, running asks and the newest answer of each plan as blobs.
type freeAskStore struct {
	blobs home.BlobStore
	now   func() time.Time
}

func (s freeAskStore) read(ctx context.Context, pk, sk string, out any) (bool, error) {
	body, found, err := s.blobs.GetBlob(ctx, pk, sk)
	if err != nil || !found {
		return false, err
	}
	return true, json.Unmarshal(body, out)
}

func (s freeAskStore) write(ctx context.Context, pk, sk string, v any) error {
	body, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return s.blobs.PutBlob(ctx, pk, sk, body, s.now())
}

func (s freeAskStore) ReadAnswer(ctx context.Context, family, key string) (a askceap.Answer, ok bool, err error) {
	ok, err = s.read(ctx, answerPrefix+family, key, &a)
	return a, ok, err
}

func (s freeAskStore) SaveAnswer(ctx context.Context, family string, a *askceap.Answer) error {
	return s.write(ctx, answerPrefix+family, a.Key, a)
}

func (s freeAskStore) ReadAsk(ctx context.Context, family, id string) (p askceap.Pending, ok bool, err error) {
	ok, err = s.read(ctx, askPrefix+family, id, &p)
	return p, ok, err
}

func (s freeAskStore) SaveAsk(ctx context.Context, family string, p *askceap.Pending) error {
	return s.write(ctx, askPrefix+family, p.AskID, p)
}

func (s freeAskStore) ReadPlanAnswer(ctx context.Context, family, key string) (a askceap.Answer, ok bool, err error) {
	ok, err = s.read(ctx, planAnsPrefix+family, key, &a)
	return a, ok, err
}

func (s freeAskStore) SavePlanAnswer(ctx context.Context, family, key string, a *askceap.Answer) error {
	return s.write(ctx, planAnsPrefix+family, key, a)
}

// freeAskBudget holds Athena runs under the athena kind and model calls under ai, on the family's owning unit.
type freeAskBudget struct {
	limits *org.Limiter
	now    func() time.Time
}

// Reserve holds a run's cost, and tries again when another ask changed the same budget items at the same time.
func (b freeAskBudget) Reserve(ctx context.Context, unit, kind string, usd float64) (string, error) {
	var err error
	for n := range spendTries {
		var id string
		if id, err = b.limits.CheckStart(ctx, unit, kind, usd, b.now().Add(askTimeout)); !errors.Is(err, org.ErrConflict) {
			return id, err
		}
		time.Sleep(time.Duration(50*(n+1)) * time.Millisecond)
	}
	return "", err
}

func (b freeAskBudget) Settle(ctx context.Context, id string, usd float64) error {
	return b.limits.Settle(ctx, id, usd)
}

func (b freeAskBudget) CheckAI(ctx context.Context, unit string, usd float64) error {
	_, err := b.limits.CheckStart(ctx, unit, org.KindAI, usd, time.Time{})
	return err
}

// SpendAI adds a model call's cost; a write that loses a race with another ask's write is tried again, and a spend
// that still fails is logged so the answer is not lost for it.
func (b freeAskBudget) SpendAI(ctx context.Context, unit string, usd float64) error {
	var err error
	for n := range spendTries {
		if err = b.limits.AddSpend(ctx, unit, org.KindAI, usd); err == nil {
			return nil
		}
		time.Sleep(time.Duration(50*(n+1)) * time.Millisecond)
	}
	slog.WarnContext(ctx, "add the ask's AI spend", "unit", unit, "usd", usd, "error", err)
	return nil
}

// BedrockModel is a free ask's model: one Converse call at temperature 0 through the personal-value guard, priced
// by its tokens.
type BedrockModel struct {
	Client      llm.Converser
	ModelID     string
	InPer1K     float64
	OutPer1K    float64
	MaxTokens   int32
	CallTimeout time.Duration
}

func (m BedrockModel) Converse(ctx context.Context, system, user string) (text string, costUSD float64, err error) {
	ctx, cancel := context.WithTimeout(ctx, m.CallTimeout)
	defer cancel()
	in := &bedrockruntime.ConverseInput{ModelId: aws.String(m.ModelID),
		System:          []types.SystemContentBlock{&types.SystemContentBlockMemberText{Value: system}},
		Messages:        []types.Message{{Role: types.ConversationRoleUser, Content: []types.ContentBlock{&types.ContentBlockMemberText{Value: user}}}},
		InferenceConfig: &types.InferenceConfiguration{Temperature: aws.Float32(0), MaxTokens: aws.Int32(m.MaxTokens)}}
	var out *bedrockruntime.ConverseOutput
	for n := range modelTries {
		if out, err = m.Client.Converse(ctx, in); err == nil || ctx.Err() != nil {
			break
		}
		time.Sleep(time.Duration(400*(n+1)) * time.Millisecond)
	}
	if err != nil {
		return "", 0, fmt.Errorf("converse: %w: %w", llm.ErrUnavailable, err)
	}
	if u := out.Usage; u != nil {
		costUSD = float64(aws.ToInt32(u.InputTokens))/1000*m.InPer1K + float64(aws.ToInt32(u.OutputTokens))/1000*m.OutPer1K
	}
	msg, ok := out.Output.(*types.ConverseOutputMemberMessage)
	if !ok {
		return "", costUSD, nil
	}
	var b strings.Builder
	for _, block := range msg.Value.Content {
		if t, ok := block.(*types.ContentBlockMemberText); ok {
			b.WriteString(t.Value)
		}
	}
	return b.String(), costUSD, nil
}
