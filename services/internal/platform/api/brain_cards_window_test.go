package api

import (
	"testing"

	"github.com/quannh0308/ceap/services/internal/models/brain"
)

func TestAPerfectModelCardReadsTooGoodAndItsStepWindowsHaveDays(t *testing.T) {
	c := &brain.OutcomeCard{State: "passed", Cuts: []float64{281, 355}, Spec: []byte(`{"entity":{"time":"step"}}`),
		Counts: map[string]map[string]int{"train": {"positives": 1}, "calibration": {"positives": 1}, "test": {"positives": 1}},
		Judge:  map[string]any{"auc": 0.99998, "passed": true}}
	out := convertCard(c, "fraud")
	if out.State != "failed" || out.Passed == nil || *out.Passed || out.Reason == nil {
		t.Fatalf("card = %+v", out)
	}
	want := []string{"steps before 281 (days 1 to 12)", "steps 281 to 354 (days 12 to 15)", "steps from 355 (day 15 on)"}
	for i, w := range *out.Windows {
		if w.Span == nil || *w.Span != want[i] {
			t.Errorf("window %s span = %v, want %q", w.Window, w.Span, want[i])
		}
	}
}

func TestAPerfectSlotAppReadsTooGoodAndIsNoChampion(t *testing.T) {
	r, err := decodeSlot([]byte(`{"app":"features-sql","state":"passed","champion":true,"auc":0.99998}`), "features-sql")
	if err != nil || r.State != "failed" || r.Champion == nil || *r.Champion || r.Reason == nil {
		t.Fatalf("slot = %+v, %v", r, err)
	}
}
