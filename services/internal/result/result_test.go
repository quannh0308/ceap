package result

import (
	"encoding/json"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

func TestRowMatchesTheResultsTableColumns(t *testing.T) {
	confidence := 0.9231
	row := Row{ResultID: "a", ActionID: "a", Confidence: &confidence, CapturedAt: FormatTime(time.Date(2026, 12, 9, 11, 0, 0, 5e6, time.FixedZone("x", 3600)))}
	body, err := json.Marshal(row)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	want := []string{"action_id", "captured_at", "confidence", "field", "gap_id", "kind", "program", "result_id", "run_id", "source", "subject", "value"}
	if diff := cmp.Diff(want, slices.Sorted(maps.Keys(got))); diff != "" {
		t.Fatalf("columns (-want +got):\n%s", diff)
	}
	if got["captured_at"] != "2026-12-09T10:00:00.005Z" {
		t.Fatalf("captured_at = %v", got["captured_at"])
	}
}
