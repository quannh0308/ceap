package autofill

import (
	"cmp"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"hash/fnv"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	gocmp "github.com/google/go-cmp/cmp"
	"pgregory.net/rapid"
)

const fixturePath = "../../../../../fixtures/online_retail.csv"

func TestScoreMaskedCountMath(t *testing.T) {
	counts := map[string][]ValueCount{
		"a": {{"box", "BOX", 11}},
		"b": {{"mug", "MUG", 2}},
		"c": {{"red", "RED", 10}, {"blue", "BLUE", 1}},
	}
	hidden := []HiddenValue{{"a", "box"}, {"b", "mug"}, {"c", "blue"}, {"c", "red"}}
	got := ScoreMasked("description", hidden, counts, 0.9)
	want := MaskedCheck{Field: "description", Masked: 4, Filled: 2, Correct: 1, Accuracy: 0.5, Coverage: 0.5, SmallSample: true}
	if diff := gocmp.Diff(want, got); diff != "" {
		t.Fatalf("check (-want +got):\n%s", diff)
	}
	got = ScoreMasked("description", hidden, counts, 0.8)
	want = MaskedCheck{Field: "description", Masked: 4, Filled: 3, Correct: 2, Accuracy: 0.6667, Coverage: 0.75, SmallSample: true}
	if diff := gocmp.Diff(want, got); diff != "" {
		t.Fatalf("check at 0.8 (-want +got):\n%s", diff)
	}
}

func TestScoreMaskedBlocksLowAccuracyOnLargeSamples(t *testing.T) {
	counts := map[string][]ValueCount{"s": {{"red", "RED", 60}, {"blue", "BLUE", 1}}}
	var hidden []HiddenValue
	for range 60 {
		hidden = append(hidden, HiddenValue{"s", "blue"})
	}
	got := ScoreMasked("colour", hidden, counts, 0.9)
	if got.SmallSample || !got.BlockedLowAccuracy || got.Accuracy != 0 || got.Filled != 60 {
		t.Fatalf("check = %+v, want blocked with 60 wrong fills", got)
	}
	empty := ScoreMasked("colour", nil, counts, 0.9)
	if empty.Masked != 0 || !empty.SmallSample || empty.BlockedLowAccuracy {
		t.Fatalf("empty check = %+v", empty)
	}
}

func TestPropertyMaskedCountsAreOrdered(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		counts := map[string][]ValueCount{}
		var hidden []HiddenValue
		for s := range rapid.IntRange(1, 30).Draw(t, "subjects") {
			subject := strconv.Itoa(s)
			counts[subject] = genCounts(t)
			for _, v := range counts[subject] {
				for range min(v.Count, rapid.IntRange(0, 60).Draw(t, "hide")) {
					hidden = append(hidden, HiddenValue{subject, v.Norm})
				}
			}
		}
		c := ScoreMasked("f", hidden, counts, rapid.Float64Range(0, 1).Draw(t, "min"))
		if c.Correct > c.Filled || c.Filled > c.Masked || c.Masked > MaxMasked {
			t.Fatalf("counts are out of order: %+v", c)
		}
	})
}

func TestCheckMaskedRejectsBadRows(t *testing.T) {
	for name, rows := range map[string][][]string{
		"short row":    {{"hidden", "a", "b"}},
		"unknown part": {{"other", "a", "b", "", "1"}},
		"bad count":    {{"count", "a", "b", "B", "x"}},
	} {
		e := NewEstimator(&fakeQuerier{answer: answerRows(rows)}, retailColumns, "cat")
		if _, err := e.CheckMasked(context.Background(), testRun, "description", 0.9); !errors.Is(err, ErrEstimateFailed) {
			t.Errorf("%s: err = %v, want estimate_failed", name, err)
		}
	}
}

type retailRow struct{ subject, raw string }

func readRetailFixture(t *testing.T) []retailRow {
	t.Helper()
	f, err := os.Open(fixturePath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	records, err := csv.NewReader(f).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	var out []retailRow
	for _, r := range records[1:] {
		if strings.TrimSpace(r[2]) != "" {
			out = append(out, retailRow{subject: r[1], raw: r[2]})
		}
	}
	return out
}

func hashRow(seed string, r retailRow, n int) uint64 {
	h := fnv.New64a()
	fmt.Fprintf(h, "%s\n%s\n%s\n%d", seed, r.subject, r.raw, n)
	return h.Sum64()
}

func pickHidden(rows []retailRow, seed string) []HiddenValue {
	perSubject, seen := map[string]int{}, map[retailRow]int{}
	for _, r := range rows {
		perSubject[r.subject]++
	}
	type keyed struct {
		h uint64
		r retailRow
	}
	var all []keyed
	for _, r := range rows {
		seen[r]++
		if perSubject[r.subject] >= 2 {
			all = append(all, keyed{hashRow(seed, r, seen[r]), r})
		}
	}
	slices.SortFunc(all, func(a, b keyed) int { return cmp.Compare(a.h, b.h) })
	var out []HiddenValue
	for _, k := range all[:min(len(all), MaxMasked)] {
		out = append(out, HiddenValue{k.r.subject, NormalizeValue(k.r.raw)})
	}
	return out
}

func answerFromFixture(rows []retailRow) func(string) ([][]string, error) {
	hidden := pickHidden(rows, "catalog-fill|description|2026-12-09")
	picked := map[string]bool{}
	var out [][]string
	for _, h := range hidden {
		picked[h.Subject] = true
		out = append(out, []string{partHidden, h.Subject, h.Norm, "", "1"})
	}
	counts := map[[2]string]int{}
	raws := map[[2]string]string{}
	for _, r := range rows {
		k := [2]string{r.subject, NormalizeValue(r.raw)}
		if picked[r.subject] {
			counts[k]++
			raws[k] = r.raw
		}
	}
	for k, n := range counts {
		out = append(out, []string{partCount, k[0], k[1], raws[k], strconv.Itoa(n)})
	}
	return answerRows(out)
}

func TestCheckMaskedOnTheCatalogFixtureIsAccurate(t *testing.T) {
	q := &fakeQuerier{answer: answerFromFixture(readRetailFixture(t))}
	got, err := NewEstimator(q, retailColumns, "cat").CheckMasked(context.Background(), testRun, "description", 0.9)
	if err != nil {
		t.Fatal(err)
	}
	if got.Masked != MaxMasked || got.Filled == 0 || got.SmallSample || got.BlockedLowAccuracy {
		t.Fatalf("check = %+v, want 1,000 masked rows with fills and no block", got)
	}
	t.Logf("catalog fixture masked check: %+v", got)
	if got.Accuracy < 0.9 {
		t.Fatalf("masked accuracy %.4f is below 0.9", got.Accuracy)
	}
	wantParams := []string{"'2026-12-09'", "2", "'catalog-fill|description|2026-12-09'"}
	if diff := gocmp.Diff(wantParams, q.seen[0].params); diff != "" {
		t.Fatalf("params (-want +got):\n%s", diff)
	}
	if !strings.Contains(q.seen[0].sql, "LIMIT 1000") || !strings.Contains(q.seen[0].sql, "xxhash64") {
		t.Fatalf("query:\n%s", q.seen[0].sql)
	}
}
