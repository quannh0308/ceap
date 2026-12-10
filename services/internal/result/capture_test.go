package result

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/quannh0308/ceap/services/internal/store"
)

var errBoom = errors.New("boom")

type memActions map[string]store.Action

func (m memActions) GetAction(_ context.Context, _, actionID string) (store.Action, error) {
	if actionID == "broken" {
		return store.Action{}, errBoom
	}
	a, ok := m[actionID]
	if !ok {
		return store.Action{}, store.ErrActionNotFound
	}
	return a, nil
}

type memResults struct {
	mu     sync.Mutex
	stored map[string]store.Result
	err    error
}

func (m *memResults) PutResult(_ context.Context, r store.Result) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return m.err
	}
	if _, ok := m.stored[r.ActionID]; ok {
		return store.ErrAlreadyAnswered
	}
	m.stored[r.ActionID] = r
	return nil
}

type memOptOuts struct {
	scopes []string
	err    error
}

func (m *memOptOuts) PutOptOut(_ context.Context, person, programID, _ string, _ time.Time) error {
	m.scopes = append(m.scopes, person+"/"+programID)
	return m.err
}

type memRows struct {
	mu   sync.Mutex
	rows []Row
	err  error
}

func (m *memRows) SendRecords(_ context.Context, items []any) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, item := range items {
		m.rows = append(m.rows, item.(Row))
	}
	return m.err
}

type memEvents struct {
	mu     sync.Mutex
	events []capturedEvent
	err    error
}

func (m *memEvents) Publish(_ context.Context, _ string, detail any) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.events = append(m.events, detail.(capturedEvent))
	return m.err
}

type captureHarness struct {
	deps    Deps
	results *memResults
	optOuts *memOptOuts
	rows    *memRows
	events  *memEvents
}

func newCaptureHarness() *captureHarness {
	h := &captureHarness{results: &memResults{stored: map[string]store.Result{}}, optOuts: &memOptOuts{}, rows: &memRows{}, events: &memEvents{}}
	actions := memActions{"a1": {RunID: "r1", ActionID: "a1", ProgramID: "review-request", GapID: "g1", Subject: "o1", Field: "review_score", Kind: "ask", PersonKey: "p1"}}
	actions["a2"] = store.Action{RunID: "r1", ActionID: "a2", ProgramID: "catalog-fill", Kind: "ask"}
	h.deps = Deps{Key: testKey, Actions: actions, Results: h.results, OptOuts: h.optOuts, Rows: h.rows, Events: h.events, Now: func() time.Time { return issuedAt }}
	return h
}

func tokenFor(actionID string) string { return SignToken(testKey, "r1", actionID, issuedAt.Add(TokenTTL)) }

func TestCaptureResultStoresTheAnswer(t *testing.T) {
	h := newCaptureHarness()
	out, err := CaptureResult(context.Background(), h.deps, ResultInput{Token: tokenFor("a1"), Kind: KindAnswer, Answer: " 5 "})
	if err != nil || out != (Captured{ResultID: "a1", ActionID: "a1", RunID: "r1"}) {
		t.Fatalf("out %+v, err %v", out, err)
	}
	r := h.results.stored["a1"]
	if r.Answer != "5" || r.Source != SourcePerson || r.Kind != KindAnswer || !r.CapturedAt.Equal(issuedAt) {
		t.Fatalf("result %+v", r)
	}
	row := h.rows.rows[0]
	if row.Kind != "ask" || row.Value != "5" || row.Confidence != nil || row.Program != "review-request" || row.CapturedAt != "2026-12-09T10:00:00.000Z" {
		t.Fatalf("row %+v", row)
	}
	if len(h.events.events) != 1 || h.events.events[0].ResultID != "a1" {
		t.Fatalf("events %+v", h.events.events)
	}
	if _, err := CaptureResult(context.Background(), h.deps, ResultInput{Token: tokenFor("a1"), Kind: KindAnswer, Answer: "1"}); !errors.Is(err, store.ErrAlreadyAnswered) {
		t.Fatalf("err = %v", err)
	}
}

func TestCaptureResultStoresOptOuts(t *testing.T) {
	h := newCaptureHarness()
	for _, scope := range []string{"program", ScopeAll} {
		if _, err := CaptureResult(context.Background(), h.deps, ResultInput{Token: tokenFor("a1"), Kind: KindOptOut, Scope: scope}); err != nil {
			t.Fatal(err)
		}
	}
	if strings.Join(h.optOuts.scopes, ",") != "p1/review-request,p1/" {
		t.Fatalf("opt-outs %v", h.optOuts.scopes)
	}
}

func TestCaptureResultErrors(t *testing.T) {
	cases := []struct {
		name   string
		in     ResultInput
		change func(*captureHarness)
		want   error
	}{
		{"bad token", ResultInput{Token: "x.y", Kind: KindAnswer, Answer: "5"}, nil, ErrInvalidToken},
		{"unknown action", ResultInput{Token: tokenFor("zz"), Kind: KindAnswer, Answer: "5"}, nil, ErrInvalidToken},
		{"read fails", ResultInput{Token: tokenFor("broken"), Kind: KindAnswer, Answer: "5"}, nil, errBoom},
		{"kind", ResultInput{Token: tokenFor("a1"), Kind: "maybe"}, nil, ErrBadResult},
		{"empty answer", ResultInput{Token: tokenFor("a1"), Kind: KindAnswer, Answer: " "}, nil, ErrBadResult},
		{"long answer", ResultInput{Token: tokenFor("a1"), Kind: KindAnswer, Answer: strings.Repeat("x", MaxAnswerLength+1)}, nil, ErrBadResult},
		{"no person", ResultInput{Token: tokenFor("a2"), Kind: KindOptOut}, nil, ErrBadResult},
		{"store", ResultInput{Token: tokenFor("a1"), Kind: KindAnswer, Answer: "5"}, func(h *captureHarness) { h.results.err = errBoom }, errBoom},
		{"rows", ResultInput{Token: tokenFor("a1"), Kind: KindAnswer, Answer: "5"}, func(h *captureHarness) { h.rows.err = errBoom }, errBoom},
		{"events", ResultInput{Token: tokenFor("a1"), Kind: KindAnswer, Answer: "5"}, func(h *captureHarness) { h.events.err = errBoom }, errBoom},
		{"opt-out store", ResultInput{Token: tokenFor("a1"), Kind: KindOptOut}, func(h *captureHarness) { h.optOuts.err = errBoom }, errBoom},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := newCaptureHarness()
			if c.change != nil {
				c.change(h)
			}
			if _, err := CaptureResult(context.Background(), h.deps, c.in); !errors.Is(err, c.want) {
				t.Fatalf("err = %v, want %v", err, c.want)
			}
		})
	}
}

func TestFirstAnswerWins(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		h := newCaptureHarness()
		answers := rapid.SliceOfN(rapid.StringMatching(`[1-5]`), 1, 8).Draw(t, "answers")
		accepted := 0
		first := ""
		for _, a := range answers {
			_, err := CaptureResult(context.Background(), h.deps, ResultInput{Token: tokenFor("a1"), Kind: KindAnswer, Answer: a})
			if err == nil {
				accepted++
				first = a
				continue
			}
			if !errors.Is(err, store.ErrAlreadyAnswered) {
				t.Fatal(err)
			}
		}
		if accepted != 1 || first != answers[0] || h.results.stored["a1"].Answer != answers[0] || len(h.rows.rows) != 1 {
			t.Fatalf("accepted %d, stored %+v for %v", accepted, h.results.stored["a1"], answers)
		}
	})
}
