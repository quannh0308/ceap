package obs

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

func decodeLines(t *testing.T, buf *bytes.Buffer) []map[string]any {
	t.Helper()
	var out []map[string]any
	for line := range strings.SplitSeq(strings.TrimSpace(buf.String()), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("line %q is not JSON: %v", line, err)
		}
		out = append(out, m)
	}
	return out
}

func TestParseRoot(t *testing.T) {
	cases := map[string]string{
		"Root=1-abc-def;Parent=1;Sampled=1": "1-abc-def",
		"Parent=1; Root=1-x":                "1-x",
		"":                                  "",
		"Parent=1":                          "",
	}
	for in, want := range cases {
		if got := ParseRoot(in); got != want {
			t.Errorf("ParseRoot(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestTraceIDSources(t *testing.T) {
	t.Setenv(lambdaTraceID, "Root=1-env;Sampled=1")
	ctx := context.Background()
	if got := TraceID(ctx); got != "1-env" {
		t.Fatalf("env trace = %q", got)
	}
	ctx = context.WithValue(ctx, lambdaCtxKey, "Root=1-ctx") //nolint:revive,staticcheck // aws-lambda-go stores the header under this string key
	if got := TraceID(ctx); got != "1-ctx" {
		t.Fatalf("lambda ctx trace = %q", got)
	}
	if got := LambdaHeader(ctx); got != "Root=1-ctx" {
		t.Fatalf("header = %q", got)
	}
	if got := TraceID(WithTrace(ctx, "1-set")); got != "1-set" {
		t.Fatalf("set trace = %q", got)
	}
}

func TestLoggerAddsIDs(t *testing.T) {
	t.Setenv(lambdaTraceID, "")
	var buf bytes.Buffer
	log := NewLogger(&buf).With("svc", "api")
	if _, ok := log.WithGroup("g").Handler().(Handler); !ok {
		t.Fatal("group handler lost the ids")
	}
	ctx := WithAction(WithRun(WithTrace(context.Background(), "1-t"), "run-1"), "act-1")
	log.InfoContext(ctx, "hello", "k", "v")
	NewLogger(&buf).InfoContext(context.Background(), "bare")
	lines := decodeLines(t, &buf)
	if lines[0]["traceId"] != "1-t" || lines[0]["runId"] != "run-1" || lines[0]["actionId"] != "act-1" || lines[0]["svc"] != "api" {
		t.Fatalf("first line = %v", lines[0])
	}
	if _, ok := lines[1]["traceId"]; ok {
		t.Fatalf("bare line has a trace id: %v", lines[1])
	}
}

func TestInstallSetsDefault(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	defer slog.SetDefault(prev)
	Install(&buf)
	slog.InfoContext(WithTrace(context.Background(), "1-d"), "x")
	if decodeLines(t, &buf)[0]["traceId"] != "1-d" {
		t.Fatal("default logger has no trace id")
	}
}

func TestEveryLineCarriesTheSameTrace(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		id := rapid.StringMatching(`1-[0-9a-f]{8}-[0-9a-f]{24}`).Draw(rt, "id")
		n := rapid.IntRange(1, 20).Draw(rt, "n")
		var buf bytes.Buffer
		log := NewLogger(&buf)
		ctx := WithTrace(context.Background(), id)
		for i := range n {
			log.InfoContext(ctx, "step", "i", i)
		}
		for line := range strings.SplitSeq(strings.TrimSpace(buf.String()), "\n") {
			var m map[string]any
			_ = json.Unmarshal([]byte(line), &m)
			if m["traceId"] != id {
				rt.Fatalf("line %q lacks trace %s", line, id)
			}
		}
	})
}
