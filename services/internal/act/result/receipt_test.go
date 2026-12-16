package result

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/platform/store"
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

func TestCaptureReceipts(t *testing.T) {
	h := newCaptureHarness()
	h.deps.Actions.(memActions)["h1"] = store.Action{RunID: "r1", ActionID: "h1", ProgramID: "win-back", Kind: "hand_off"}
	file := strings.Join([]string{
		`{"receiptToken":"` + tokenFor("h1") + `","status":"sent"}`,
		``,
		`{"receiptToken":"` + tokenFor("h1") + `","status":"delivered"}`,
		`{"status":"sent"}`,
		`not json`,
		`{"receiptToken":"forged","status":"sent"}`,
	}, "\n")
	counts, err := CaptureReceipts(context.Background(), h.deps, strings.NewReader(file))
	if err != nil {
		t.Fatal(err)
	}
	if counts.Statuses["sent"] != 1 || counts.Rejected != 4 {
		t.Errorf("counts %+v", counts)
	}
	if h.results.stored["h1"].Kind != KindReceipt {
		t.Errorf("stored %+v", h.results.stored["h1"])
	}
}

func TestCaptureReceiptsStopsOnStoreError(t *testing.T) {
	h := newCaptureHarness()
	file := `{"receiptToken":"` + tokenFor("missing-store") + `","status":"sent"}`
	h.deps.Actions = failingActions{}
	if _, err := CaptureReceipts(context.Background(), h.deps, strings.NewReader(file)); err == nil {
		t.Error("want the store error")
	}
}

type failingActions struct{}

func (failingActions) GetAction(context.Context, string, string) (store.Action, error) {
	return store.Action{}, errors.New("table unavailable")
}
