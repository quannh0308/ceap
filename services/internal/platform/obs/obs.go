package obs

import (
	"context"
	"io"
	"log/slog"
	"os"
	"strings"
)

const (
	TraceHeader   = "X-Ceap-Trace"
	lambdaTraceID = "_X_AMZN_TRACE_ID"
	lambdaCtxKey  = "x-amzn-trace-id"
)

type ctxKey int

const (
	traceKey ctxKey = iota
	runKey
	actionKey
)

func WithTrace(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, traceKey, id)
}

func WithRun(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, runKey, id)
}

func WithAction(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, actionKey, id)
}

func TraceID(ctx context.Context) string {
	if id, _ := ctx.Value(traceKey).(string); id != "" {
		return id
	}
	return ParseRoot(LambdaHeader(ctx))
}

func LambdaHeader(ctx context.Context) string {
	if header, _ := ctx.Value(lambdaCtxKey).(string); header != "" {
		return header
	}
	return os.Getenv(lambdaTraceID)
}

func ParseRoot(header string) string {
	for part := range strings.SplitSeq(header, ";") {
		if root, ok := strings.CutPrefix(strings.TrimSpace(part), "Root="); ok {
			return root
		}
	}
	return ""
}

// Handler adds the trace, run and action ids of the context to every record.
type Handler struct {
	slog.Handler
}

func (h Handler) Handle(ctx context.Context, r slog.Record) error {
	addID(&r, "traceId", TraceID(ctx))
	addID(&r, "runId", stringValue(ctx, runKey))
	addID(&r, "actionId", stringValue(ctx, actionKey))
	return h.Handler.Handle(ctx, r)
}

func (h Handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return Handler{Handler: h.Handler.WithAttrs(attrs)}
}

func (h Handler) WithGroup(name string) slog.Handler {
	return Handler{Handler: h.Handler.WithGroup(name)}
}

func addID(r *slog.Record, key, value string) {
	if value != "" {
		r.AddAttrs(slog.String(key, value))
	}
}

func stringValue(ctx context.Context, key ctxKey) string {
	v, _ := ctx.Value(key).(string)
	return v
}

func NewLogger(w io.Writer) *slog.Logger {
	return slog.New(Handler{Handler: slog.NewJSONHandler(w, nil)})
}

func Install(w io.Writer) *slog.Logger {
	logger := NewLogger(w)
	slog.SetDefault(logger)
	return logger
}
