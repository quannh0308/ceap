package readout

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"pgregory.net/rapid"

	"github.com/quannh0308/ceap/services/internal/act/program"
)

var winBack = program.Spec{
	Program: "win-back", Success: "outcome_query", Holdout: 0.1,
	Actions:  []program.Action{{Kind: "hand_off", To: "s3", Suggested: "win_back_offer"}},
	Receipts: &program.Receipts{WindowDays: 5},
}

func TestReadoutCountsReceiptsAndNeverCallsAMissingOneSent(t *testing.T) {
	q := &fakeRunner{answers: map[string][]Row{
		"max_by": {{"sent", "37"}, {"skipped", "4"}, {"failed", "1"}, {"unknown", "7"}, {"pending", "2"}},
	}}
	r, err := BuildReadout(context.Background(), q, winBack, window, Extras{})
	if err != nil {
		t.Fatal(err)
	}
	want := &Delivery{HandedOff: 51, Sent: 37, Skipped: 4, Failed: 1, Unknown: 7, Pending: 2, ReceiptDays: 5}
	if diff := cmp.Diff(want, r.Delivery); diff != "" {
		t.Fatal(diff)
	}
	if !strings.Contains(strings.Join(r.Warnings, ","), WarnUnknown) {
		t.Fatalf("warnings %v", r.Warnings)
	}
	at := slices.IndexFunc(q.calls, func(c string) bool { return strings.Contains(c, "max_by") })
	sql := q.calls[at]
	if !strings.Contains(sql, "INTERVAL '5' DAY") || !strings.Contains(sql, "NOT a.dry_run") {
		t.Fatalf("sql %s", sql)
	}
	if got := q.params[at]; got[0] != "'win-back'" || got[1] != "'win-back'" || len(got) != 4 {
		t.Fatalf("params %v", got)
	}
}

func TestReadoutHasNoDeliveryWithoutAHandOff(t *testing.T) {
	r, err := BuildReadout(context.Background(), reviewRunner(), reviewRequest, window, Extras{})
	if err != nil || r.Delivery != nil {
		t.Fatalf("delivery %+v err %v", r.Delivery, err)
	}
}

func TestReadoutRejectsABadReceiptRow(t *testing.T) {
	for _, row := range []Row{{"sent"}, {"sent", "x"}} {
		q := &fakeRunner{answers: map[string][]Row{"max_by": {row}}}
		if _, err := BuildReadout(context.Background(), q, winBack, window, Extras{}); err == nil {
			t.Fatalf("row %v: want an error", row)
		}
	}
}

func TestDeliveryCountsAddUpToHandedOff(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		d := &Delivery{}
		statuses := []string{"sent", "skipped", "failed", "unknown", "pending", "other"}
		total := 0
		for range rapid.IntRange(0, 20).Draw(t, "rows") {
			n := rapid.IntRange(0, 1000).Draw(t, "n")
			d.add(rapid.SampledFrom(statuses).Draw(t, "status"), n)
			total += n
		}
		if d.Sent+d.Skipped+d.Failed+d.Unknown+d.Pending != total || d.HandedOff != total {
			t.Fatalf("%+v total %d", d, total)
		}
	})
}
