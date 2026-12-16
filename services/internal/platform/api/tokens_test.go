package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/quannh0308/ceap/services/internal/platform/access"
	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/platform/org/orgtest"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

var tokenNow = time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)

type memTokens struct {
	mu     sync.Mutex
	tokens map[string]*ApprovalToken
	err    error
}

func newMemTokens() *memTokens { return &memTokens{tokens: map[string]*ApprovalToken{}} }

func (m *memTokens) PutToken(_ context.Context, t ApprovalToken) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.tokens[t.ID] = &t
	return m.err
}

func (m *memTokens) ListTokens(_ context.Context, granter string) ([]ApprovalToken, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []ApprovalToken
	for _, t := range m.tokens {
		if t.Granter == granter {
			out = append(out, *t)
		}
	}
	return out, m.err
}

func (m *memTokens) RevokeToken(_ context.Context, granter, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.tokens[id]
	if !ok || t.Granter != granter {
		return ErrTokenNotFound
	}
	t.Revoked = true
	return nil
}

func (m *memTokens) UseToken(_ context.Context, id string, hash []byte, scope TokenScope, now time.Time) (ApprovalToken, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.tokens[id]
	if !ok || !AcceptsUse(t, hash, scope, now) {
		return ApprovalToken{}, errors.New("condition failed")
	}
	t.UsesLeft--
	return *t, nil
}

type fixedApprovers map[string]bool

func (f fixedApprovers) IsApprover(_ context.Context, programID, person string) (bool, error) {
	return f[programID+"/"+person], nil
}

func newTokenRequest() TokenRequest {
	return TokenRequest{ProgramID: "review-request", Tools: []string{ToolStartRun, ToolApproveRun}, Uses: 2, ExpiresInHours: 24, Label: "nightly"}
}

func TestIssueTokenValidatesItsFields(t *testing.T) {
	approvers := fixedApprovers{"review-request/ana": true}
	cases := map[string]func(*TokenRequest){
		"programId":      func(r *TokenRequest) { r.ProgramID = "" },
		"tools":          func(r *TokenRequest) { r.Tools = []string{"put_actions"} },
		"uses":           func(r *TokenRequest) { r.Uses = 11 },
		"expiresInHours": func(r *TokenRequest) { r.ExpiresInHours = 73 },
	}
	for field, change := range cases {
		req := newTokenRequest()
		change(&req)
		_, _, err := IssueToken(context.Background(), newMemTokens(), approvers, req, "ana", tokenNow)
		if err == nil || !strings.Contains(err.Error(), field) {
			t.Fatalf("%s: err = %v", field, err)
		}
	}
}

func TestIssuedTokenStoresOnlyTheHashAndVerifiesOnce(t *testing.T) {
	tokens, approvers := newMemTokens(), fixedApprovers{"review-request/ana": true}
	req := newTokenRequest()
	req.Uses = 1
	tok, secret, err := IssueToken(context.Background(), tokens, approvers, req, "ana", tokenNow)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(tokens.tokens[tok.ID].Hash), secret) || len(tok.Hash) != 32 {
		t.Fatal("the store must hold only the SHA-256 hash")
	}
	got, err := VerifyApproval(context.Background(), tokens, approvers, secret, "review-request", ToolApproveRun, tokenNow)
	if err != nil || got.Granter != "ana" {
		t.Fatalf("verify = %+v, %v", got, err)
	}
	if _, err := VerifyApproval(context.Background(), tokens, approvers, secret, "review-request", ToolApproveRun, tokenNow); !errors.Is(err, ErrApprovalRequired) {
		t.Fatalf("second use err = %v", err)
	}
}

func TestVerifyApprovalRefusesBadTokens(t *testing.T) {
	tokens, approvers := newMemTokens(), fixedApprovers{"review-request/ana": true}
	_, secret, _ := IssueToken(context.Background(), tokens, approvers, newTokenRequest(), "ana", tokenNow)
	cases := map[string]func() (string, string, string, time.Time){
		"missing": func() (string, string, string, time.Time) { return "", "review-request", ToolStartRun, tokenNow },
		"no dot": func() (string, string, string, time.Time) {
			return "ceap_at_x", "review-request", ToolStartRun, tokenNow
		},
		"wrong": func() (string, string, string, time.Time) {
			return secret + "x", "review-request", ToolStartRun, tokenNow
		},
		"other program": func() (string, string, string, time.Time) { return secret, "catalog-fill", ToolStartRun, tokenNow },
		"other tool":    func() (string, string, string, time.Time) { return secret, "review-request", "put_actions", tokenNow },
		"expired": func() (string, string, string, time.Time) {
			return secret, "review-request", ToolStartRun, tokenNow.Add(25 * time.Hour)
		},
	}
	for name, build := range cases {
		s, program, tool, at := build()
		if _, err := VerifyApproval(context.Background(), tokens, approvers, s, program, tool, at); !errors.Is(err, ErrApprovalRequired) {
			t.Fatalf("%s: err = %v", name, err)
		}
	}
	if _, err := VerifyApproval(context.Background(), tokens, fixedApprovers{}, secret, "review-request", ToolStartRun, tokenNow); !errors.Is(err, ErrApprovalRequired) {
		t.Fatalf("former approver: err = %v", err)
	}
}

type tokenModel struct {
	tokens    *memTokens
	approvers fixedApprovers
	token     ApprovalToken
	secret    string
	uses      int
	now       time.Time
	revoked   bool
	successes int
}

func (m *tokenModel) runUse(rt *rapid.T) {
	_, err := VerifyApproval(context.Background(), m.tokens, m.approvers, m.secret, "review-request", ToolStartRun, m.now)
	allowed := !m.revoked && m.now.Before(m.token.ExpiresAt) && m.successes < m.uses
	if (err == nil) != allowed {
		rt.Fatalf("use at %s revoked=%v successes=%d: err=%v", m.now, m.revoked, m.successes, err)
	}
	if err == nil {
		m.successes++
	}
}

func (m *tokenModel) runStep(rt *rapid.T, step string) {
	switch step {
	case "revoke":
		m.revoked = true
		_ = m.tokens.RevokeToken(context.Background(), "ana", m.token.ID)
	case "wait":
		m.now = m.now.Add(time.Duration(rapid.IntRange(1, 20).Draw(rt, "hours")) * time.Hour)
	default:
		m.runUse(rt)
	}
}

func TestNoTokenIsAcceptedAfterExpiryRevocationOrLastUse(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		m := &tokenModel{tokens: newMemTokens(), approvers: fixedApprovers{"review-request/ana": true}, now: tokenNow}
		req := newTokenRequest()
		req.Uses = rapid.IntRange(1, 10).Draw(rt, "uses")
		m.uses = req.Uses
		var err error
		if m.token, m.secret, err = IssueToken(context.Background(), m.tokens, m.approvers, req, "ana", tokenNow); err != nil {
			rt.Fatal(err)
		}
		for _, step := range rapid.SliceOfN(rapid.SampledFrom([]string{"use", "revoke", "wait"}), 1, 30).Draw(rt, "steps") {
			m.runStep(rt, step)
		}
	})
}

func TestTokenUsesHoldUnderConcurrentCalls(t *testing.T) {
	tokens, approvers := newMemTokens(), fixedApprovers{"review-request/ana": true}
	req := newTokenRequest()
	req.Uses = 3
	_, secret, _ := IssueToken(context.Background(), tokens, approvers, req, "ana", tokenNow)
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok := 0
	for range 20 {
		wg.Go(func() {
			if _, err := VerifyApproval(context.Background(), tokens, approvers, secret, "review-request", ToolStartRun, tokenNow); err == nil {
				mu.Lock()
				ok++
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if ok != 3 {
		t.Fatalf("successes = %d, want 3", ok)
	}
}

func serveTokens(t *testing.T, tokens *memTokens, approvers fixedApprovers, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	deps := Deps{Tokens: tokens, Approvers: approvers, Now: func() time.Time { return tokenNow }, Person: func(context.Context) string { return "ana" }}
	rec := httptest.NewRecorder()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	newTestHandler(config.Config{}, deps).ServeHTTP(rec, r)
	return rec
}

func TestTokenRoutes(t *testing.T) {
	tokens, approvers := newMemTokens(), fixedApprovers{"review-request/ana": true}
	body := `{"programId":"review-request","tools":["start_run","approve_run"],"uses":3,"expiresInHours":24,"label":"nightly agent"}`
	created := serveTokens(t, tokens, approvers, http.MethodPost, "/tokens", body)
	if created.Code != http.StatusCreated || !strings.Contains(created.Body.String(), `"secret":"ceap_at_tk_`) {
		t.Fatalf("201: %d %s", created.Code, created.Body.String())
	}
	listed := serveTokens(t, tokens, approvers, http.MethodGet, "/tokens", "")
	if listed.Code != http.StatusOK || strings.Contains(listed.Body.String(), "secret") || strings.Contains(listed.Body.String(), "ceap_at_") {
		t.Fatalf("list leaks or fails: %d %s", listed.Code, listed.Body.String())
	}
	var id string
	for k := range tokens.tokens {
		id = k
	}
	if rec := serveTokens(t, tokens, approvers, http.MethodDelete, "/tokens/"+id, ""); rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
		t.Fatalf("204: %d %s", rec.Code, rec.Body.String())
	}
	if rec := serveTokens(t, tokens, approvers, http.MethodDelete, "/tokens/nope", ""); rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "ceap_at_") {
		t.Fatalf("404: %d", rec.Code)
	}
}

func TestTokenRouteErrors(t *testing.T) {
	approvers := fixedApprovers{"review-request/ana": true}
	bad := serveTokens(t, newMemTokens(), approvers, http.MethodPost, "/tokens", `{"programId":"review-request","tools":["start_run"],"uses":0,"expiresInHours":24}`)
	if bad.Code != http.StatusBadRequest || !strings.Contains(bad.Body.String(), `"field":"uses"`) {
		t.Fatalf("400: %d %s", bad.Code, bad.Body.String())
	}
	forbidden := serveTokens(t, newMemTokens(), fixedApprovers{}, http.MethodPost, "/tokens", `{"programId":"review-request","tools":["start_run"],"uses":1,"expiresInHours":1}`)
	if forbidden.Code != http.StatusForbidden || !strings.Contains(forbidden.Body.String(), "not_an_approver") || strings.Contains(forbidden.Body.String(), "ceap_at_") {
		t.Fatalf("403: %d %s", forbidden.Code, forbidden.Body.String())
	}
	broken := newMemTokens()
	broken.err = errors.New("down")
	if rec := serveTokens(t, broken, approvers, http.MethodGet, "/tokens", ""); rec.Code != http.StatusInternalServerError {
		t.Fatalf("list error: %d", rec.Code)
	}
	if rec := serveTokens(t, broken, approvers, http.MethodPost, "/tokens", `{"programId":"review-request","tools":["start_run"],"uses":1,"expiresInHours":1}`); rec.Code != http.StatusInternalServerError {
		t.Fatalf("put error: %d", rec.Code)
	}
}

type fakeAskConfigs struct {
	cfg store.ExecutorConfig
	err error
}

func (f fakeAskConfigs) GetExecutorConfig(context.Context, string, string) (store.ExecutorConfig, error) {
	return f.cfg, f.err
}

func TestExecutorApprovers(t *testing.T) {
	ctx := context.Background()
	ok, err := ExecutorApprovers{Configs: fakeAskConfigs{cfg: store.ExecutorConfig{ApproverIDs: []string{"ana"}}}}.IsApprover(ctx, "p", "ana")
	if !ok || err != nil {
		t.Fatalf("approver: %v %v", ok, err)
	}
	if ok, _ := (ExecutorApprovers{Configs: fakeAskConfigs{err: store.ErrExecutorNotConnected}}).IsApprover(ctx, "p", "ana"); ok {
		t.Fatal("no ask config must mean no approver")
	}
	if _, err := (ExecutorApprovers{Configs: fakeAskConfigs{err: errors.New("down")}}).IsApprover(ctx, "p", "ana"); err == nil {
		t.Fatal("want the read error")
	}
}

func TestVerifyApprovalRefusesATokenWhoseGranterLostTheRight(t *testing.T) {
	m := orgtest.Example()
	m.Enforce = org.ModeOn
	m.Owners["program|review-request"] = org.Owner{Kind: "program", ID: "review-request", Unit: "u_care"}
	m.Give("ana", "u_care", org.Approver)
	resolver := org.NewResolver(m, nil)
	approvers := Guard(config.Config{}, Deps{Approvers: fixedApprovers{}}, access.NewDecider(resolver, m, nil), m).RunApprovers()
	tokens := newMemTokens()
	req := newTokenRequest()
	_, secret, err := IssueToken(context.Background(), tokens, approvers, req, "ana", tokenNow)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyApproval(context.Background(), tokens, approvers, secret, "review-request", ToolApproveRun, tokenNow); err != nil {
		t.Fatalf("first use: %v", err)
	}
	if err := m.DeleteMember(context.Background(), "ana", "u_care"); err != nil {
		t.Fatal(err)
	}
	resolver.Forget("ana")
	if _, err := VerifyApproval(context.Background(), tokens, approvers, secret, "review-request", ToolStartRun, tokenNow); !errors.Is(err, ErrApprovalRequired) {
		t.Fatalf("after the granter lost approve: %v", err)
	}
}
