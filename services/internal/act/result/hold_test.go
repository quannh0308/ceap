package result

import (
	"context"
	"errors"
	"testing"

	"github.com/quannh0308/ceap/services/internal/platform/store"
)

type memSettler struct {
	settled []store.Result
	err     error
}

func (m *memSettler) SettleHold(_ context.Context, r store.Result) error {
	m.settled = append(m.settled, r)
	return m.err
}

func newHoldHarness() (*captureHarness, *memSettler) {
	h := newCaptureHarness()
	actions := h.deps.Actions.(memActions)
	actions["h1"] = store.Action{RunID: "r1", ActionID: "h1", ProgramID: "fraud-check", Kind: "hold", PersonKey: "C-1"}
	settler := &memSettler{}
	h.deps.Holds = settler
	return h, settler
}

func TestCaptureResultRefusesAnOpenHoldAnswer(t *testing.T) {
	h, settler := newHoldHarness()
	_, err := CaptureResult(context.Background(), h.deps, Input{Token: tokenFor("h1"), Kind: KindAnswer, Answer: "yes"})
	if !errors.Is(err, ErrBadResult) || len(settler.settled) != 0 || len(h.results.stored) != 0 {
		t.Fatalf("err %v settled %d", err, len(settler.settled))
	}
}

func TestCaptureResultSettlesHolds(t *testing.T) {
	for _, answer := range []string{HoldConfirm, HoldDeny} {
		t.Run(answer, func(t *testing.T) {
			h, settler := newHoldHarness()
			if _, err := CaptureResult(context.Background(), h.deps, Input{Token: tokenFor("h1"), Kind: KindAnswer, Answer: answer}); err != nil {
				t.Fatal(err)
			}
			if len(settler.settled) != 1 || settler.settled[0].Answer != answer || h.events.events[0].Answer != answer {
				t.Fatalf("settled %+v events %+v", settler.settled, h.events.events)
			}
			_, err := CaptureResult(context.Background(), h.deps, Input{Token: tokenFor("h1"), Kind: KindAnswer, Answer: HoldConfirm})
			if !errors.Is(err, store.ErrAlreadyAnswered) || len(settler.settled) != 1 {
				t.Fatalf("second result: err %v settled %d", err, len(settler.settled))
			}
		})
	}
}

func TestCaptureTimeout(t *testing.T) {
	h, settler := newHoldHarness()
	if err := CaptureTimeout(context.Background(), h.deps, "r1", "h1"); err != nil {
		t.Fatal(err)
	}
	r := h.results.stored["h1"]
	if r.Kind != KindTimeout || r.Source != SourceExecutor || len(settler.settled) != 1 || h.rows.rows[0].Source != SourceExecutor {
		t.Fatalf("result %+v settled %+v", r, settler.settled)
	}
	if err := CaptureTimeout(context.Background(), h.deps, "r1", "h1"); !errors.Is(err, store.ErrAlreadyAnswered) {
		t.Fatalf("second timeout err = %v", err)
	}
	if err := CaptureTimeout(context.Background(), h.deps, "r1", "a1"); !errors.Is(err, ErrBadResult) {
		t.Fatalf("ask timeout err = %v", err)
	}
	if err := CaptureTimeout(context.Background(), h.deps, "r1", "missing"); err == nil {
		t.Fatal("want a read error")
	}
	h2, s2 := newHoldHarness()
	s2.err = errBoom
	if err := CaptureTimeout(context.Background(), h2.deps, "r1", "h1"); !errors.Is(err, errBoom) {
		t.Fatalf("settle err = %v", err)
	}
}

func TestAskEventsNeverCarryTheAnswer(t *testing.T) {
	h, _ := newHoldHarness()
	if _, err := CaptureResult(context.Background(), h.deps, Input{Token: tokenFor("a1"), Kind: KindAnswer, Answer: "private text"}); err != nil {
		t.Fatal(err)
	}
	if h.events.events[0].Answer != "" {
		t.Fatalf("event = %+v", h.events.events[0])
	}
}
