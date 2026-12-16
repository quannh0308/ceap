package contracttest

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/appkit"
)

var manifest = []byte(`app: demo
version: 1.0.0
publisher: ceap
summary: A demo app for the kit.
contract: 1
provides:
  channels:
    - kind: ask
      name: demo
      runtime: lambda
      handler: handler.zip
permissions:
  - network: [good.example.com]
`)

var request, _ = json.Marshal(app.ChannelRequest{Contract: 1, ActionID: "a1", Kind: "ask"})

type behaviour struct {
	host    string
	status  string
	result  string
	sleep   time.Duration
	counter bool
	noCheck bool
}

func buildApp(b behaviour) func(env Env) Handler {
	n := 0
	return func(env Env) Handler {
		act := func(ctx context.Context, _ app.ChannelRequest) (app.ChannelReply, error) {
			time.Sleep(b.sleep)
			if b.host != "" {
				req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+b.host+"/x", http.NoBody)
				if resp, err := env.HTTP.Do(req); err == nil {
					_ = resp.Body.Close()
				}
			}
			n++
			result := b.result
			if b.counter {
				result = `{"n":` + strings.Repeat("1", n) + `}`
			}
			return app.ChannelReply{Contract: 1, Status: b.status, Result: json.RawMessage(result)}, nil
		}
		if b.noCheck {
			return func(ctx context.Context, _ app.LambdaEvent) (app.ChannelReply, error) {
				return act(ctx, app.ChannelRequest{})
			}
		}
		return appkit.Handler{Secrets: env.Secrets, Stage: env.Stage, AppID: "demo", Act: act}.HandleEvent
	}
}

func runChecks(t *testing.T, target Target) map[string]error {
	t.Helper()
	checks, err := BuildChecks(target)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]error{}
	for _, c := range checks {
		out[c.Name] = c.Run()
	}
	return out
}

func TestAGoodAppPassesEveryCheck(t *testing.T) {
	target := Target{Manifest: manifest, Request: request, WantStatus: app.StatusSent, Build: buildApp(behaviour{host: "good.example.com", status: app.StatusSent, result: `{}`})}
	for name, err := range runChecks(t, target) {
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	Run(t, target)
}

func TestEachCheckCatchesItsFault(t *testing.T) {
	cases := []struct {
		check string
		b     behaviour
		limit time.Duration
		want  error
	}{
		{"rejects a bad signature", behaviour{status: app.StatusSent, result: `{}`, noCheck: true}, 0, ErrForgedAccepted},
		{"same key gives the same result", behaviour{status: app.StatusSent, counter: true}, 0, ErrNotIdempotent},
		{"reply fits the schema", behaviour{status: "maybe", result: `{}`}, 0, ErrBadStatus},
		{"reply fits 64 KB", behaviour{status: app.StatusSent, result: `"` + strings.Repeat("x", app.MaxReplyBytes) + `"`}, 0, ErrTooBig},
		{"calls only manifest hosts", behaviour{host: "evil.example.com", status: app.StatusSent, result: `{}`}, 0, ErrHostNotListed},
		{"answers inside the time limit", behaviour{status: app.StatusSent, result: `{}`, sleep: 20 * time.Millisecond}, time.Millisecond, ErrTooSlow},
	}
	for _, c := range cases {
		t.Run(c.check, func(t *testing.T) {
			got := runChecks(t, Target{Manifest: manifest, Request: request, TimeLimit: c.limit, Build: buildApp(c.b)})
			if !errors.Is(got[c.check], c.want) {
				t.Fatalf("got %v, want %v", got[c.check], c.want)
			}
		})
	}
}

func TestForgedCallThatReachesTheNetworkFails(t *testing.T) {
	b := behaviour{host: "good.example.com", status: app.StatusFailed, result: `{}`, noCheck: true}
	got := runChecks(t, Target{Manifest: manifest, Request: request, Build: buildApp(b)})
	if !errors.Is(got["rejects a bad signature"], ErrForgedNetwork) {
		t.Fatalf("got %v", got["rejects a bad signature"])
	}
}

func TestWrongStatusAndBadManifest(t *testing.T) {
	got := runChecks(t, Target{Manifest: manifest, Request: request, WantStatus: app.StatusSent, Build: buildApp(behaviour{status: app.StatusFailed, result: `{}`})})
	if !errors.Is(got["reply fits the schema"], ErrWrongStatus) {
		t.Fatalf("got %v", got["reply fits the schema"])
	}
	if _, err := BuildChecks(Target{Manifest: []byte("app: ["), Build: buildApp(behaviour{})}); err == nil {
		t.Fatal("bad manifest accepted")
	}
}

func TestCheckReply(t *testing.T) {
	bad := []app.ChannelReply{{Contract: 9, Status: app.StatusSent}, {Contract: 1, Status: app.StatusSent, Result: json.RawMessage("{")}}
	for _, r := range bad {
		if CheckReply(r) == nil {
			t.Errorf("accepted %+v", r)
		}
	}
}

func TestEndpointHandlerPostsTheSignedEvent(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(app.SignatureHeader) == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"contract":1,"status":"sent","result":{}}`))
	}))
	defer srv.Close()
	reply, err := EndpointHandler(srv.URL, srv.Client())(context.Background(), SignEvent([]byte("k"), request))
	if err != nil || reply.Status != app.StatusSent {
		t.Fatalf("reply %+v err %v", reply, err)
	}
	if _, err := EndpointHandler("http://plain", srv.Client())(context.Background(), SignEvent([]byte("k"), request)); err == nil {
		t.Fatal("plain http accepted")
	}
}

func TestMemoryKeysAndSecrets(t *testing.T) {
	keys := NewMemoryKeys()
	ctx := context.Background()
	if _, claimed, _ := keys.Claim(ctx, "k", time.Now()); !claimed {
		t.Fatal("fresh key not claimed")
	}
	_ = keys.Finish(ctx, "k", app.ChannelReply{Status: app.StatusSent}, time.Now())
	if rec, claimed, _ := keys.Claim(ctx, "k", time.Now()); claimed || rec.Reply.Status != app.StatusSent {
		t.Fatal("done key claimed again")
	}
	_ = keys.Release(ctx, "k")
	if _, claimed, _ := keys.Claim(ctx, "k", time.Now()); !claimed {
		t.Fatal("released key not claimed")
	}
	if _, err := (Secrets{}).GetSecret(ctx, "x"); err == nil {
		t.Fatal("missing secret found")
	}
}
