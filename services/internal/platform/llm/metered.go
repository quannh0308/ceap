package llm

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
)

// Usage is one Bedrock try: its model, the family it worked for, and the tokens it returned. A failed try counts too.
type Usage struct {
	Model  string
	Family string
	In     int
	Out    int
	Embed  bool
	Failed bool
}

// Recorder adds one try to the cost ledger.
type Recorder interface {
	RecordModel(ctx context.Context, u Usage)
}

// LogRecorder writes each try as one log line; it is the default until the cost ledger's recorder is wired.
type LogRecorder struct{ Logger *slog.Logger }

func (r LogRecorder) RecordModel(ctx context.Context, u Usage) {
	l := r.Logger
	if l == nil {
		l = slog.Default()
	}
	l.InfoContext(ctx, "bedrock usage", "model", u.Model, "family", u.Family, "in", u.In, "out", u.Out, "embed", u.Embed, "failed", u.Failed)
}

// Metered wraps the Bedrock client once per command, so every Converse and InvokeModel try is recorded.
type Metered struct {
	inner    BedrockAPI
	recorder Recorder
	family   func(context.Context) string
}

// NewMetered wraps a client; a nil recorder logs each try, and family names the family a context works for.
func NewMetered(inner BedrockAPI, recorder Recorder, family func(context.Context) string) *Metered {
	if recorder == nil {
		recorder = LogRecorder{}
	}
	if family == nil {
		family = func(context.Context) string { return "" }
	}
	return &Metered{inner: inner, recorder: recorder, family: family}
}

func (m *Metered) Converse(ctx context.Context, in *bedrockruntime.ConverseInput, opts ...func(*bedrockruntime.Options)) (*bedrockruntime.ConverseOutput, error) {
	out, err := m.inner.Converse(ctx, in, opts...)
	u := Usage{Model: aws.ToString(in.ModelId), Family: m.family(ctx), Failed: err != nil}
	if out != nil && out.Usage != nil {
		u.In, u.Out = int(aws.ToInt32(out.Usage.InputTokens)), int(aws.ToInt32(out.Usage.OutputTokens))
	}
	m.recorder.RecordModel(ctx, u)
	return out, err
}

// InvokeModel records the call as an embedding, with the input token count the model returns.
func (m *Metered) InvokeModel(ctx context.Context, in *bedrockruntime.InvokeModelInput, opts ...func(*bedrockruntime.Options)) (*bedrockruntime.InvokeModelOutput, error) {
	return m.Embed(ctx, in, opts...)
}

// Embed calls an embedding model and records its inputTextTokenCount.
func (m *Metered) Embed(ctx context.Context, in *bedrockruntime.InvokeModelInput, opts ...func(*bedrockruntime.Options)) (*bedrockruntime.InvokeModelOutput, error) {
	out, err := m.inner.InvokeModel(ctx, in, opts...)
	u := Usage{Model: aws.ToString(in.ModelId), Family: m.family(ctx), Embed: true, Failed: err != nil}
	if out != nil {
		var body struct {
			Tokens int `json:"inputTextTokenCount"`
		}
		if json.Unmarshal(out.Body, &body) == nil {
			u.In = body.Tokens
		}
	}
	m.recorder.RecordModel(ctx, u)
	return out, err
}
