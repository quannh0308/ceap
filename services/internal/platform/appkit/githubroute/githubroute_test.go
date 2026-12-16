package githubroute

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

func (s secrets) GetSecret(context.Context, string) ([]byte, error) { return []byte("ghp-test"), s.err }

type fakeGitHub struct {
	srv     *httptest.Server
	issues  []map[string]any
	status  int
	queries []string
}

func newFakeGitHub(t *testing.T) *fakeGitHub {
	t.Helper()
	f := &fakeGitHub{status: http.StatusOK}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if f.status != http.StatusOK || r.URL.Path != "/repos/acme/data/issues" || r.Header.Get("Authorization") != "Bearer ghp-test" {
			w.WriteHeader(max(f.status, http.StatusBadRequest))
			return
		}
		if r.Method == http.MethodGet {
			f.queries = append(f.queries, r.URL.Query().Get("labels"))
			f.writeMatches(w, r.URL.Query().Get("labels"))
			return
		}
		var in map[string]any
		_ = json.NewDecoder(r.Body).Decode(&in)
		in["number"], in["html_url"] = len(f.issues)+1, "https://github.example/acme/data/issues/1"
		f.issues = append(f.issues, in)
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(in)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeGitHub) writeMatches(w http.ResponseWriter, label string) {
	out := []map[string]any{}
	for _, is := range f.issues {
		raw, _ := json.Marshal(is["labels"])
		if strings.Contains(string(raw), `"`+label+`"`) {
			out = append(out, is)
		}
	}
	_ = json.NewEncoder(w).Encode(out)
}

func (f *fakeGitHub) deps() Deps {
	return Deps{HTTP: f.srv.Client(), Secrets: secrets{}, Stage: "dev", APIURL: f.srv.URL}
}

var routeReq = app.ChannelRequest{
	ActionID: "a1", Kind: "route", Config: map[string]string{"repo": "acme/data"},
	Gap: map[string]any{"programId": "data-fix", "runId": "r1", "subject": "orders/2026-12-01", "value": "missing partition"},
}

func TestRouteGapOpensOneIssuePerAction(t *testing.T) {
	f := newFakeGitHub(t)
	for i := range 3 {
		reply, err := RouteGap(context.Background(), f.deps(), routeReq)
		if err != nil || reply.Status != app.StatusSent || !strings.Contains(string(reply.Result), `"number":1`) {
			t.Fatalf("call %d: reply %+v err %v", i, reply, err)
		}
	}
	if len(f.issues) != 1 || f.queries[0] != "ceap:a1" {
		t.Fatalf("issues %v queries %v", f.issues, f.queries)
	}
	is := f.issues[0]
	if !strings.Contains(is["title"].(string), "orders/2026-12-01") || !strings.Contains(is["body"].(string), "missing partition") {
		t.Fatalf("issue %v", is)
	}
	other := routeReq
	other.ActionID = "a2"
	if _, err := RouteGap(context.Background(), f.deps(), other); err != nil || len(f.issues) != 2 {
		t.Fatalf("second action: %v issues %d", err, len(f.issues))
	}
}

func TestRouteGapFailures(t *testing.T) {
	f := newFakeGitHub(t)
	bad := routeReq
	bad.Config = map[string]string{"repo": "not a repo"}
	if reply, err := RouteGap(context.Background(), f.deps(), bad); err != nil || reply.Status != app.StatusFailed {
		t.Fatalf("bad repo: %+v %v", reply, err)
	}
	f.status = http.StatusBadGateway
	if _, err := RouteGap(context.Background(), f.deps(), routeReq); !errors.Is(err, app.ErrTransient) {
		t.Fatalf("5xx: %v", err)
	}
	f.status = http.StatusForbidden
	if reply, err := RouteGap(context.Background(), f.deps(), routeReq); err != nil || reply.Status != app.StatusFailed {
		t.Fatalf("403: %+v %v", reply, err)
	}
	d := f.deps()
	d.Secrets = secrets{err: errors.New("denied")}
	if _, err := RouteGap(context.Background(), d, routeReq); err == nil {
		t.Fatal("missing token accepted")
	}
	d = f.deps()
	d.APIURL = "http://127.0.0.1:1"
	if _, err := RouteGap(context.Background(), d, routeReq); !errors.Is(err, app.ErrTransient) {
		t.Fatalf("down: %v", err)
	}
}
