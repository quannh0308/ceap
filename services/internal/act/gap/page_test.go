package gap

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/prove/readout"
)

type pageQuerier struct {
	rows []readout.Row
	err  error
	seen []string
}

func (q *pageQuerier) RunQuery(_ context.Context, sql string, params []string) ([]readout.Row, error) {
	q.seen = append(q.seen, sql)
	if q.err != nil {
		return nil, q.err
	}
	var limit int
	if _, err := fmt.Sscanf(sql[strings.LastIndex(sql, "LIMIT"):], "LIMIT %d", &limit); err != nil {
		return nil, err
	}
	var out []readout.Row
	for _, r := range q.rows {
		if r[0] > params[1] && len(out) < limit {
			out = append(out, r)
		}
	}
	return out, nil
}

func gapRow(id string) readout.Row {
	return readout.Row{id, "85123A", "description", "true", "auto_fill", "treated", "executed"}
}

func TestReadPageMasksSubjectsAndPages(t *testing.T) {
	q := &pageQuerier{rows: []readout.Row{gapRow("0a"), gapRow("0b"), gapRow("0c")}}
	page, err := ReadPage(context.Background(), q, PageRequest{RunID: "r", Limit: 2, MaskSubjects: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Gaps) != 2 || page.Gaps[0].Subject != "99999A" || page.NextCursor != EncodeCursor("0b") || !page.Gaps[0].Eligible {
		t.Fatalf("page = %+v", page)
	}
	last, err := ReadPage(context.Background(), q, PageRequest{RunID: "r", Cursor: page.NextCursor})
	if err != nil || len(last.Gaps) != 1 || last.NextCursor != "" || last.Gaps[0].Subject != "85123A" {
		t.Fatalf("last = %+v %v", last, err)
	}
}

func TestReadPageRejectsBadInput(t *testing.T) {
	var field *dataset.FieldError
	for _, req := range []PageRequest{{Limit: 101}, {Limit: -1}, {Cursor: "!!"}, {Cursor: EncodeCursor("not hex")}} {
		if _, err := ReadPage(context.Background(), &pageQuerier{}, req); !errors.As(err, &field) {
			t.Errorf("%+v: err = %v", req, err)
		}
	}
	if _, err := ReadPage(context.Background(), &pageQuerier{err: errors.New("athena")}, PageRequest{}); err == nil {
		t.Fatal("expected a query error")
	}
	for _, row := range []readout.Row{{"0a"}, {"0a", "s", "f", "maybe", "", "", ""}} {
		if _, err := ReadPage(context.Background(), &pageQuerier{rows: []readout.Row{row}}, PageRequest{}); !errors.Is(err, readout.ErrBadRow) {
			t.Errorf("%v: err = %v", row, err)
		}
	}
}

func TestFollowingCursorsReturnsEveryGapOnceInOrder(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		ids := rapid.SliceOfNDistinct(rapid.StringMatching(`[0-9a-f]{16}`), 0, 60, rapid.ID[string]).Draw(rt, "ids")
		slices.Sort(ids)
		q := &pageQuerier{}
		for _, id := range ids {
			q.rows = append(q.rows, gapRow(id))
		}
		limit := rapid.IntRange(1, MaxPageSize).Draw(rt, "limit")
		var got []string
		cursor := ""
		for range len(ids) + 2 {
			page, err := ReadPage(context.Background(), q, PageRequest{RunID: "r", Cursor: cursor, Limit: limit})
			if err != nil {
				rt.Fatal(err)
			}
			for _, g := range page.Gaps {
				got = append(got, g.GapID)
			}
			if cursor = page.NextCursor; cursor == "" {
				break
			}
		}
		if !slices.Equal(got, ids) {
			rt.Fatalf("got %v want %v", got, ids)
		}
	})
}
