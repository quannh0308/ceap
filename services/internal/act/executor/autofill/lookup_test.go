package autofill

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/quannh0308/ceap/services/internal/act/chooser"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
)

var testRun = chooser.RunRef{
	RunID: "01JF3Q8M6Y4K2T9W0B5N7C1D2E", ProgramID: "catalog-fill", Mode: "live", RunDay: "2026-12-09",
	DatasetID: "online_retail", SubjectColumn: "stock_code", ProgramVersion: 3, DatasetVersion: 2,
}

type query struct {
	sql    string
	params []string
}

type fakeQuerier struct {
	answer func(sql string) ([][]string, error)
	seen   []query
}

func (f *fakeQuerier) QueryRows(_ context.Context, sql string, params []string) ([][]string, error) {
	f.seen = append(f.seen, query{sql, params})
	return f.answer(sql)
}

type fakeProfiles struct {
	columns []string
	err     error
}

func (f fakeProfiles) ReadProfile(context.Context, string, int) ([]dataset.ColumnProfile, error) {
	out := make([]dataset.ColumnProfile, len(f.columns))
	for i, c := range f.columns {
		out[i] = dataset.ColumnProfile{Name: c}
	}
	return out, f.err
}

var retailColumns = fakeProfiles{columns: []string{"invoice", "stock_code", "description", "quantity"}}

func answerRows(rows [][]string) func(string) ([][]string, error) {
	return func(string) ([][]string, error) { return rows, nil }
}

func TestLookupCandidatesPicksTheTopValuePerSubject(t *testing.T) {
	q := &fakeQuerier{answer: answerRows([][]string{
		{"22142", "zinc lace box", "ZINC LACE BOX", "11"},
		{"22142", "zinc box", "Zinc Box", "1"},
		{"20308", "zinc lace clock", "ZINC LACE CLOCK", "2"},
	})}
	got, err := NewEstimator(q, retailColumns, "cat").lookupCandidates(context.Background(), testRun, "description")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]Candidate{
		"22142": {Subject: "22142", TopValue: "ZINC LACE BOX", TopNorm: "zinc lace box", TopCount: 11, Total: 12},
		"20308": {Subject: "20308", TopValue: "ZINC LACE CLOCK", TopNorm: "zinc lace clock", TopCount: 2, Total: 2},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("candidates (-want +got):\n%s", diff)
	}
	if len(q.seen) != 1 {
		t.Fatalf("queries = %d, want 1", len(q.seen))
	}
	sql := q.seen[0].sql
	for _, part := range []string{`"cat"."ceap"."ds_online_retail"`, `"cat"."ceap"."gaps"`, `CAST("stock_code" AS varchar)`, `CAST("description" AS varchar)`, "run_id = ?"} {
		if !strings.Contains(sql, part) {
			t.Errorf("query has no %s:\n%s", part, sql)
		}
	}
	wantParams := []string{"'2026-12-09'", "2", "'catalog-fill'", "'2026-12-09'", "'01JF3Q8M6Y4K2T9W0B5N7C1D2E'", "'description'"}
	if diff := cmp.Diff(wantParams, q.seen[0].params); diff != "" {
		t.Fatalf("params (-want +got):\n%s", diff)
	}
}

func TestLookupCandidatesRejectsBadRows(t *testing.T) {
	for name, rows := range map[string][][]string{
		"short row": {{"a", "b", "c"}},
		"bad count": {{"a", "b", "c", "many"}},
	} {
		q := &fakeQuerier{answer: answerRows(rows)}
		_, err := NewEstimator(q, retailColumns, "cat").lookupCandidates(context.Background(), testRun, "description")
		if !errors.Is(err, ErrEstimateFailed) {
			t.Errorf("%s: err = %v, want estimate_failed", name, err)
		}
	}
}

func TestQueryRowsRetriesTwiceThenStops(t *testing.T) {
	calls := 0
	q := &fakeQuerier{answer: func(string) ([][]string, error) {
		calls++
		if calls < 3 {
			return nil, errors.New("throttled")
		}
		return [][]string{{"ok"}}, nil
	}}
	e := NewEstimator(q, retailColumns, "cat")
	if _, err := e.queryRows(context.Background(), "q", nil); err != nil {
		t.Fatalf("the third try should pass: %v", err)
	}
	calls = -10
	_, err := e.queryRows(context.Background(), "q", nil)
	if !errors.Is(err, ErrEstimateFailed) || len(q.seen) != 6 {
		t.Fatalf("err = %v after %d queries, want estimate_failed after 6", err, len(q.seen))
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := e.queryRows(ctx, "q", nil); !errors.Is(err, ErrEstimateFailed) || len(q.seen) != 7 {
		t.Fatalf("a canceled context should stop at once: %v after %d", err, len(q.seen))
	}
}

func TestCheckColumnsRefusesUnknownFields(t *testing.T) {
	e := NewEstimator(&fakeQuerier{}, retailColumns, "cat")
	cases := []struct {
		name   string
		fields []string
		want   error
	}{
		{"known", []string{"stock_code", "description"}, nil},
		{"not in the schema", []string{"colour"}, ErrUnknownField},
		{"a quote", []string{`description"; DROP`}, ErrUnknownField},
	}
	for _, c := range cases {
		if err := e.checkColumns(context.Background(), testRun, c.fields...); !errors.Is(err, c.want) {
			t.Errorf("%s: err = %v, want %v", c.name, err, c.want)
		}
	}
	broken := NewEstimator(&fakeQuerier{}, fakeProfiles{err: errors.New("down")}, "cat")
	if err := broken.checkColumns(context.Background(), testRun, "description"); err == nil {
		t.Fatal("a profile error should fail")
	}
}

func TestQuoteHelpers(t *testing.T) {
	if got := quoteIdentifier(`a"b`); got != `"a""b"` {
		t.Errorf("quoteIdentifier = %s", got)
	}
	if got := quoteLiteral("it's"); got != "'it''s'" {
		t.Errorf("quoteLiteral = %s", got)
	}
}
