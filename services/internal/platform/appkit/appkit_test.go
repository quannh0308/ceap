package appkit

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/quannh0308/ceap/services/internal/platform/app"
)

type secrets map[string]string

func (s secrets) GetSecret(_ context.Context, name string) ([]byte, error) {
	v, ok := s[name]
	if !ok {
		return nil, errors.New("no secret " + name)
	}
	return []byte(v), nil
}

func signedEvent(key string, req app.ChannelRequest) app.LambdaEvent {
	body, _ := json.Marshal(req)
	return app.LambdaEvent{Headers: map[string]string{app.SignatureHeader: app.SignBody([]byte(key), body)}, Body: string(body)}
}

func newHandler(acted *[]string) Handler {
	return Handler{
		Secrets: secrets{"ceap/dev/app/slack-ask/signing-key": "k"}, Stage: "dev", AppID: "slack-ask",
		Act: func(_ context.Context, req app.ChannelRequest) (app.ChannelReply, error) {
			*acted = append(*acted, req.ActionID)
			return SentReply(map[string]string{"ok": "1"})
		},
	}
}

func TestHandleEventChecksTheSignatureBeforeActing(t *testing.T) {
	var acted []string
	h := newHandler(&acted)
	req := app.ChannelRequest{Contract: 1, ActionID: "a1", Kind: "ask"}
	reply, err := h.HandleEvent(context.Background(), signedEvent("k", req))
	if err != nil || reply.Status != app.StatusSent || len(acted) != 1 {
		t.Fatalf("reply %+v err %v", reply, err)
	}
	reply, err = h.HandleEvent(context.Background(), signedEvent("other", req))
	if err != nil || reply.Status != app.StatusFailed || len(acted) != 1 {
		t.Fatalf("forged: reply %+v err %v", reply, err)
	}
	bad := app.LambdaEvent{Headers: map[string]string{app.SignatureHeader: app.SignBody([]byte("k"), []byte("{}"))}, Body: "{}"}
	if reply, _ := h.HandleEvent(context.Background(), bad); reply.Status != app.StatusFailed {
		t.Fatalf("empty request: %+v", reply)
	}
	h.AppID = "other"
	if _, err := h.HandleEvent(context.Background(), signedEvent("k", req)); err == nil {
		t.Fatal("missing key accepted")
	}
}

func TestAllowHostsRefusesOtherHosts(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	defer srv.Close()
	host := srv.Listener.Addr().(interface{ String() string }).String()
	client := &http.Client{Transport: AllowHosts(srv.Client().Transport, ParseHosts(" 127.0.0.1 , slack.com,"))}
	resp, err := client.Get(srv.URL)
	if err != nil || resp.StatusCode != http.StatusNoContent {
		t.Fatalf("allowed host %s: %v", host, err)
	}
	_ = resp.Body.Close()
	for _, u := range []string{"https://example.com/x", "http://slack.com/api"} {
		if _, err := client.Get(u); !errors.Is(err, ErrHostNotAllowed) {
			t.Errorf("%s: %v", u, err)
		}
	}
}

func TestCheckStatusAndSettleError(t *testing.T) {
	cases := map[int]bool{http.StatusOK: false, http.StatusTooManyRequests: true, http.StatusBadGateway: true, http.StatusNotFound: false}
	for code, transient := range cases {
		err := CheckStatus(&http.Response{StatusCode: code}, "call")
		if errors.Is(err, app.ErrTransient) != transient || (code == http.StatusOK) != (err == nil) {
			t.Errorf("%d: %v", code, err)
		}
	}
	if _, err := SettleError(app.ErrTransient); err == nil {
		t.Fatal("transient error must reach the executor")
	}
	if reply, err := SettleError(errors.New("denied")); err != nil || reply.Status != app.StatusFailed {
		t.Fatalf("reply %+v err %v", reply, err)
	}
	if _, err := SentReply(func() {}); err == nil {
		t.Fatal("unencodable result accepted")
	}
}

func signedConnectorEvent(key string, req app.ConnectorRequest) app.LambdaEvent {
	body, _ := json.Marshal(req)
	return app.LambdaEvent{Headers: map[string]string{app.SignatureHeader: app.SignBody([]byte(key), body)}, Body: string(body)}
}

func TestConnectorHandlerChecksTheSignatureBeforeFetching(t *testing.T) {
	var fetched []string
	h := ConnectorHandler{
		Secrets: secrets{"ceap/dev/app/csv-url-connector/signing-key": "k"}, Stage: "dev", AppID: "csv-url-connector",
		Fetch: func(_ context.Context, req app.ConnectorRequest) (app.ChannelReply, error) {
			fetched = append(fetched, req.RunID)
			return SentReply(map[string]int{"bytes": 1})
		},
	}
	req := app.ConnectorRequest{Contract: 1, RunID: "r1", DatasetID: "d1", Upload: app.UploadTarget{URL: "https://landing.example.org/"}}
	if reply, err := h.HandleEvent(context.Background(), signedConnectorEvent("k", req)); err != nil || reply.Status != app.StatusSent || len(fetched) != 1 {
		t.Fatalf("reply %+v err %v", reply, err)
	}
	if reply, err := h.HandleEvent(context.Background(), signedConnectorEvent("other", req)); err != nil || reply.Status != app.StatusFailed || len(fetched) != 1 {
		t.Fatalf("forged: reply %+v err %v", reply, err)
	}
	noUpload := req
	noUpload.Upload.URL = ""
	if reply, _ := h.HandleEvent(context.Background(), signedConnectorEvent("k", noUpload)); reply.Status != app.StatusFailed || len(fetched) != 1 {
		t.Fatalf("no upload: %+v", reply)
	}
	h.AppID = "other"
	if _, err := h.HandleEvent(context.Background(), signedConnectorEvent("k", req)); err == nil {
		t.Fatal("missing key accepted")
	}
}
