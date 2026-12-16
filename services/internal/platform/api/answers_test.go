package api

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/act/result"
	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

var answerKey = []byte("0123456789abcdef0123456789abcdef")

type answerActions struct{}

func (answerActions) GetAction(_ context.Context, runID, actionID string) (store.Action, error) {
	if actionID != "a1" {
		return store.Action{}, store.ErrActionNotFound
	}
	return store.Action{RunID: runID, ActionID: actionID, ProgramID: "review-request", Subject: "<o1>", Field: "review_score", Kind: "ask", PersonKey: "p1"}, nil
}

type answerResults struct{ seen int }

func (a *answerResults) PutResult(context.Context, store.Result) error {
	a.seen++
	if a.seen > 1 {
		return store.ErrAlreadyAnswered
	}
	return nil
}

type answerSink struct{}

func (answerSink) SendRecords(context.Context, []any) error { return nil }

func (answerSink) Publish(context.Context, string, any) error { return nil }

func (answerSink) PutOptOut(context.Context, string, string, string, time.Time) error { return nil }

func answerDeps() Deps {
	return Deps{Results: result.Deps{Key: answerKey, Actions: answerActions{}, Results: &answerResults{}, OptOuts: answerSink{}, Rows: answerSink{}, Events: answerSink{}}}
}

func answerToken(actionID string, expires time.Time) string {
	return result.SignToken(answerKey, "r1", actionID, expires)
}

func TestGetAnswerPageRendersTheForms(t *testing.T) {
	deps := answerDeps()
	deps.Now = func() time.Time { return fixedNow }
	token := answerToken("a1", fixedNow.Add(time.Hour))
	rec := httptest.NewRecorder()
	newTestHandler(config.Config{Stage: "dev"}, deps).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/answer?token="+url.QueryEscape(token), http.NoBody))
	body, _ := io.ReadAll(rec.Body)
	page := string(body)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "text/html" || !strings.Contains(page, "What is the review_score for &lt;o1&gt;?") {
		t.Fatalf("status %d, page %s", rec.Code, page)
	}
	if strings.Count(page, `action="/results"`) != 2 || !strings.Contains(page, `value="opt_out"`) {
		t.Fatalf("page %s", page)
	}
}

func TestGetAnswerPageErrors(t *testing.T) {
	for _, c := range []struct {
		token, code string
		status      int
	}{
		{answerToken("a1", fixedNow.Add(-time.Hour)), "token_expired", http.StatusGone},
		{answerToken("zz", fixedNow.Add(time.Hour)), "invalid_token", http.StatusUnauthorized},
		{"bad", "invalid_token", http.StatusUnauthorized},
	} {
		code, body := serve(t, answerDeps(), http.MethodGet, "/answer?token="+url.QueryEscape(c.token), "")
		if code != c.status || body["code"] != c.code {
			t.Fatalf("status %d, body %v", code, body)
		}
	}
}

func TestPostResultsAcceptsJSONAndForms(t *testing.T) {
	deps := answerDeps()
	token := answerToken("a1", fixedNow.Add(time.Hour))
	code, body := serve(t, deps, http.MethodPost, "/results", `{"token":"`+token+`","kind":"answer","answer":"5"}`)
	if code != http.StatusCreated || body["resultId"] != "a1" || body["actionId"] != "a1" {
		t.Fatalf("status %d, body %v", code, body)
	}
	code, body = serve(t, deps, http.MethodPost, "/results", `{"token":"`+token+`","kind":"answer","answer":"4"}`)
	if code != http.StatusConflict || body["code"] != "already_answered" {
		t.Fatalf("status %d, body %v", code, body)
	}
	form := url.Values{"token": {token}, "kind": {"opt_out"}, "scope": {"all"}}.Encode()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/results", strings.NewReader(form))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	deps.Now = func() time.Time { return fixedNow }
	newTestHandler(config.Config{Stage: "dev"}, deps).ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("form status %d, body %s", rec.Code, rec.Body.String())
	}
	code, body = serve(t, deps, http.MethodPost, "/results", `{"token":"`+token+`","kind":"answer","answer":""}`)
	if code != http.StatusBadRequest || body["code"] != "invalid_result" {
		t.Fatalf("status %d, body %v", code, body)
	}
}
