package slackask

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/platform/app"
)

type secrets struct{ err error }

func (s secrets) GetSecret(context.Context, string) ([]byte, error) {
	return []byte("xoxb-test"), s.err
}

type fakeSlack struct {
	srv    *httptest.Server
	posted []map[string]any
	auth   string
	status int
	reply  string
}

func newFakeSlack(t *testing.T) *fakeSlack {
	t.Helper()
	f := &fakeSlack{status: http.StatusOK, reply: `{"ok":true,"channel":"C1","ts":"1.2"}`}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var msg map[string]any
		_ = json.NewDecoder(r.Body).Decode(&msg)
		f.posted, f.auth = append(f.posted, msg), r.Header.Get("Authorization")
		if r.URL.Path != "/chat.postMessage" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(f.status)
		_, _ = w.Write([]byte(f.reply))
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeSlack) deps() Deps {
	return Deps{HTTP: f.srv.Client(), Secrets: secrets{}, Stage: "dev", APIURL: f.srv.URL}
}

var askReq = app.ChannelRequest{
	ActionID: "a1", Kind: "ask", Config: map[string]string{"channel": "#catalog"},
	Gap: map[string]any{"subject": "85123A", "field": "description", "answerUrl": "https://api.example.com/answer?token=t"},
}

func TestPostAskSendsTheMessageWithTheAnswerButton(t *testing.T) {
	f := newFakeSlack(t)
	reply, err := PostAsk(context.Background(), f.deps(), askReq)
	if err != nil || reply.Status != app.StatusSent || string(reply.Result) != `{"channel":"C1","ts":"1.2"}` {
		t.Fatalf("reply %+v err %v", reply, err)
	}
	msg := f.posted[0]
	raw, _ := json.Marshal(msg)
	if msg["channel"] != "#catalog" || f.auth != "Bearer xoxb-test" || !strings.Contains(string(raw), "https://api.example.com/answer?token=t") || !strings.Contains(string(raw), `"actionId":"a1"`) {
		t.Fatalf("posted %s auth %s", raw, f.auth)
	}
}

func TestPostAskFailures(t *testing.T) {
	f := newFakeSlack(t)
	noChannel := askReq
	noChannel.Config = map[string]string{}
	if reply, err := PostAsk(context.Background(), f.deps(), noChannel); err != nil || reply.Status != app.StatusFailed {
		t.Fatalf("no channel: %+v %v", reply, err)
	}
	f.reply = `{"ok":false,"error":"channel_not_found"}`
	if reply, err := PostAsk(context.Background(), f.deps(), askReq); err != nil || reply.Status != app.StatusFailed || !strings.Contains(string(reply.Result), "channel_not_found") {
		t.Fatalf("not ok: %+v %v", reply, err)
	}
	f.status = http.StatusTooManyRequests
	if _, err := PostAsk(context.Background(), f.deps(), askReq); !errors.Is(err, app.ErrTransient) {
		t.Fatalf("rate limit: %v", err)
	}
	d := f.deps()
	d.Secrets = secrets{err: errors.New("denied")}
	if _, err := PostAsk(context.Background(), d, askReq); err == nil {
		t.Fatal("missing token accepted")
	}
	d = f.deps()
	d.APIURL = "http://127.0.0.1:1"
	if _, err := PostAsk(context.Background(), d, askReq); !errors.Is(err, app.ErrTransient) {
		t.Fatalf("down: %v", err)
	}
	f.status, f.reply = http.StatusOK, "not json"
	if reply, err := PostAsk(context.Background(), f.deps(), askReq); err != nil || reply.Status != app.StatusFailed {
		t.Fatalf("bad json: %+v %v", reply, err)
	}
}

func TestPostAskUsesTheDefaultChannel(t *testing.T) {
	f := newFakeSlack(t)
	req := askReq
	req.Config = map[string]string{"default_channel": "#general"}
	req.Gap = map[string]any{"subject": "s"}
	if _, err := PostAsk(context.Background(), f.deps(), req); err != nil || f.posted[0]["channel"] != "#general" {
		t.Fatalf("posted %v err %v", f.posted, err)
	}
}
