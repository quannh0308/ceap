package result

import (
	"context"
	"errors"
	"testing"

	"github.com/quannh0308/ceap/services/internal/store"
)

func TestCaptureReceipt(t *testing.T) {
	cases := []struct {
		name, action, status string
		bad                  bool
	}{
		{"sent", "h1", "sent", false},
		{"skipped", "h1", " skipped ", false},
		{"unknown status", "h1", "delivered", true},
		{"not a hand-off", "a1", "sent", true},
	}
	for _, c := range cases {
		h := newCaptureHarness()
		h.deps.Actions.(memActions)["h1"] = store.Action{RunID: "r1", ActionID: "h1", ProgramID: "win-back", Kind: "hand_off"}
		_, err := CaptureResult(context.Background(), h.deps, Input{Token: tokenFor(c.action), Kind: KindReceipt, Answer: c.status})
		if c.bad != errors.Is(err, ErrBadResult) {
			t.Errorf("%s: err %v", c.name, err)
			continue
		}
		if !c.bad && (h.results.stored["h1"].Kind != KindReceipt || h.rows.rows[0].Value == "") {
			t.Errorf("%s: stored %+v", c.name, h.results.stored["h1"])
		}
	}
}
