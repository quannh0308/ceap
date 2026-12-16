package autofill

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/quannh0308/ceap/services/internal/act/chooser"
	"github.com/quannh0308/ceap/services/internal/act/program"
)

func lookupAction(minConfidence float64) program.Action {
	return program.Action{Kind: Kind, Method: MethodLookup, MinConfidence: &minConfidence}
}

func maskedRows(subjects, wrong int) [][]string {
	var rows [][]string
	for i := range subjects {
		s := "m" + string(rune('a'+i%26)) + string(rune('a'+i/26))
		hidden := "box"
		if i < wrong {
			hidden = "mug"
		}
		rows = append(rows, []string{partHidden, s, hidden, "", "1"}, []string{partCount, s, "box", "BOX", "20"})
		if i < wrong {
			rows = append(rows, []string{partCount, s, "mug", "MUG", "1"})
		}
	}
	return rows
}

func answerEstimate(masked, lookup [][]string) func(string) ([][]string, error) {
	return func(sql string) ([][]string, error) {
		if strings.Contains(sql, "xxhash64") {
			return masked, nil
		}
		return lookup, nil
	}
}

var estimateGaps = []chooser.Gap{
	{GapID: "g1", Subject: "22142", Field: "description", Eligible: true},
	{GapID: "g2", Subject: "20308", Field: "description", Eligible: true},
	{GapID: "g3", Subject: "99999", Field: "description", Eligible: true},
}

var estimateLookup = [][]string{
	{"22142", "zinc lace box", "ZINC LACE BOX", "12"},
	{"20308", "zinc lace clock", "ZINC LACE CLOCK", "2"},
}

func TestEstimateGapsAppliesOnlyAboveTheThreshold(t *testing.T) {
	q := &fakeQuerier{answer: answerEstimate(maskedRows(60, 0), estimateLookup)}
	e := NewEstimator(q, retailColumns, "cat")
	got, err := e.EstimateGaps(context.Background(), testRun, lookupAction(0.9), estimateGaps)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]chooser.Estimate{
		"g1": {Applies: true, Confidence: 0.9231, Value: "ZINC LACE BOX", Source: "lookup_same_key:12 rows"},
		"g2": {Confidence: 0.6667, Note: NoteBelowThreshold},
		"g3": {Note: NoteNoCandidates},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("estimates (-want +got):\n%s", diff)
	}
	if len(q.seen) != 2 {
		t.Fatalf("queries = %d, want the masked check and one lookup", len(q.seen))
	}
}

func TestEstimateGapsBlocksAFieldWithLowMaskedAccuracy(t *testing.T) {
	blocked := maskedRows(60, 60)
	q := &fakeQuerier{answer: answerEstimate(blocked, estimateLookup)}
	e := NewEstimator(q, retailColumns, "cat")
	got, err := e.EstimateGaps(context.Background(), testRun, lookupAction(0.9), estimateGaps)
	if err != nil {
		t.Fatal(err)
	}
	for id, est := range got {
		if est.Applies || est.Note != NoteBlocked {
			t.Fatalf("gap %s = %+v, want blocked", id, est)
		}
	}
	if len(q.seen) != 1 {
		t.Fatalf("a blocked field should run no lookup, ran %d queries", len(q.seen))
	}
}

func TestEstimateGapsFailures(t *testing.T) {
	ok := answerEstimate(maskedRows(60, 0), estimateLookup)
	unknown := []chooser.Gap{{GapID: "g1", Subject: "1", Field: "colour", Eligible: true}}
	cases := []struct {
		name string
		q    *fakeQuerier
		gaps []chooser.Gap
		want error
	}{
		{"unknown field", &fakeQuerier{answer: ok}, unknown, ErrUnknownField},
		{"masked query fails", &fakeQuerier{answer: func(string) ([][]string, error) { return nil, errors.New("boom") }}, estimateGaps, ErrEstimateFailed},
		{"lookup query fails", &fakeQuerier{answer: answerEstimate(maskedRows(60, 0), [][]string{{"bad"}})}, estimateGaps, ErrEstimateFailed},
	}
	for _, c := range cases {
		_, err := NewEstimator(c.q, retailColumns, "cat").EstimateGaps(context.Background(), testRun, lookupAction(0.9), c.gaps)
		if !errors.Is(err, c.want) {
			t.Errorf("%s: err = %v, want %v", c.name, err, c.want)
		}
		if errors.Is(c.want, ErrUnknownField) && len(c.q.seen) != 0 {
			t.Errorf("%s: ran %d queries, want none", c.name, len(c.q.seen))
		}
	}
}

func TestEstimateGapsFallsThroughOnAnUnknownMethod(t *testing.T) {
	e := NewEstimator(&fakeQuerier{}, retailColumns, "cat")
	got, err := e.EstimateGaps(context.Background(), testRun, program.Action{Kind: Kind, Method: "other"}, estimateGaps)
	if err != nil || got["g1"].Applies || got["g1"].Note != NoteUnknownMethod {
		t.Fatalf("got %+v, %v", got["g1"], err)
	}
	if s := e.Summarize(nil); s.FellThrough != 3 || s.MinConfidence != DefaultMinConfidence {
		t.Fatalf("summary = %+v", s)
	}
}

func TestSummarizeCountsFillsAndMeanConfidence(t *testing.T) {
	e := NewEstimator(&fakeQuerier{answer: answerEstimate(maskedRows(60, 0), estimateLookup)}, retailColumns, "cat")
	if e.Summarize(nil) != nil {
		t.Fatal("an estimator that never ran has no summary")
	}
	if _, err := e.EstimateGaps(context.Background(), testRun, lookupAction(0.9), estimateGaps); err != nil {
		t.Fatal(err)
	}
	high, low := 0.95, 0.9231
	props := []chooser.Proposal{
		{GapID: "g1", Field: "description", Kind: Kind, Confidence: &high},
		{GapID: "g4", Field: "description", Kind: Kind, Confidence: &low},
		{GapID: "g2", Field: "description", Kind: "ask"},
	}
	got := e.Summarize(props)
	if got.Fills["description"] != 2 || got.MeanConfidence != 0.9366 || got.FellThrough != 2 || len(got.Masked) != 1 {
		t.Fatalf("summary = %+v", got)
	}
	if got.Masked[0].Masked != 60 || got.Masked[0].Accuracy != 1 {
		t.Fatalf("masked = %+v", got.Masked[0])
	}
}

func TestMinConfidenceOfDefaultsToPointNine(t *testing.T) {
	if got := MinConfidenceOf(program.Action{Kind: Kind}); got != DefaultMinConfidence {
		t.Fatalf("default = %v", got)
	}
	if got := MinConfidenceOf(lookupAction(0.75)); got != 0.75 {
		t.Fatalf("set = %v", got)
	}
}
