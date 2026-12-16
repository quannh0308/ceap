package appkit

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/obs"
)

func TestHandleEventLogsTheTraceHeader(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	defer slog.SetDefault(prev)
	obs.Install(&buf)
	var acted []string
	ev := signedEvent("k", app.ChannelRequest{Contract: 1, ActionID: "a1", Kind: "ask"})
	ev.Headers[obs.TraceHeader] = "1-tr"
	if _, err := newHandler(&acted).HandleEvent(context.Background(), ev); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), `"traceId":"1-tr"`) {
		t.Fatalf("log %s", buf.String())
	}
	buf.Reset()
	_, _ = ConnectorHandler{Secrets: secrets{}, Stage: "dev", AppID: "x"}.HandleEvent(context.Background(), ev)
	if !strings.Contains(buf.String(), `"traceId":"1-tr"`) {
		t.Fatalf("connector log %s", buf.String())
	}
}
