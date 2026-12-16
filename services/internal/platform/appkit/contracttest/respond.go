package contracttest

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"testing"

	"github.com/quannh0308/ceap/services/internal/platform/app"
)

func ReadManifest(t *testing.T, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	return raw
}

func Reply(req *http.Request, status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(bytes.NewReader([]byte(body))), Header: http.Header{"Content-Type": {"application/json"}}, Request: req}
}

func EndpointHandler(endpoint string, client *http.Client) Handler {
	return func(ctx context.Context, ev app.LambdaEvent) (app.ChannelReply, error) {
		call := app.SignedCall{Body: []byte(ev.Body), Signature: ev.Headers[app.SignatureHeader], Key: ev.Headers[app.KeyHeader]}
		raw, err := app.Caller{HTTP: client}.InvokeApp(ctx, app.Target{Runtime: app.TargetHTTPS, Name: endpoint}, call)
		if err != nil {
			return app.ChannelReply{}, fmt.Errorf("call %s: %w", endpoint, err)
		}
		var reply app.ChannelReply
		if err := json.Unmarshal(raw, &reply); err != nil {
			return app.ChannelReply{}, fmt.Errorf("decode reply from %s: %w", endpoint, err)
		}
		return reply, nil
	}
}
