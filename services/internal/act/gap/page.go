package gap

import (
	"context"
	"encoding/base64"
	"fmt"
	"regexp"
	"strconv"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/llm"
	"github.com/quannh0308/ceap/services/internal/prove/readout"
)

const (
	DefaultPageSize = 20
	MaxPageSize     = 100
	gapPageSQL      = `SELECT g.gap_id, g.subject, g.field, g.eligible, a.kind, a.arm, a.status FROM gaps g ` +
		`LEFT JOIN actions a ON a.run_id = g.run_id AND a.gap_id = g.gap_id ` +
		`WHERE g.run_id = ? AND g.gap_id > ? ORDER BY g.gap_id LIMIT %d`
	gapPageWidth = 7
)

var gapIDPattern = regexp.MustCompile(`^[0-9a-f]{1,64}$`)

type Row struct {
	GapID, Subject, Field string
	Eligible              bool
	Kind, Arm, Status     string
}

type Page struct {
	Gaps       []Row
	NextCursor string
}

type PageRequest struct {
	RunID, Cursor string
	Limit         int
	MaskSubjects  bool
}

func ReadPage(ctx context.Context, q readout.QueryRunner, req PageRequest) (Page, error) {
	after, err := DecodeCursor(req.Cursor)
	if err != nil {
		return Page{}, err
	}
	limit := req.Limit
	if limit == 0 {
		limit = DefaultPageSize
	}
	if limit < 1 || limit > MaxPageSize {
		return Page{}, &dataset.FieldError{Field: "limit", Reason: fmt.Sprintf("must be between 1 and %d", MaxPageSize)}
	}
	rows, err := q.RunQuery(ctx, fmt.Sprintf(gapPageSQL, limit+1), []string{req.RunID, after})
	if err != nil {
		return Page{}, fmt.Errorf("read gaps of run %s: %w", req.RunID, err)
	}
	page := Page{Gaps: make([]Row, 0, min(len(rows), limit))}
	for i, row := range rows {
		if i == limit {
			page.NextCursor = EncodeCursor(page.Gaps[limit-1].GapID)
			break
		}
		g, err := parseGapRow(row, req.MaskSubjects)
		if err != nil {
			return Page{}, err
		}
		page.Gaps = append(page.Gaps, g)
	}
	return page, nil
}

func parseGapRow(row readout.Row, mask bool) (Row, error) {
	if len(row) != gapPageWidth {
		return Row{}, fmt.Errorf("%w: %d fields, want %d", readout.ErrBadRow, len(row), gapPageWidth)
	}
	eligible, err := strconv.ParseBool(row[3])
	if err != nil {
		return Row{}, fmt.Errorf("%w: eligible %q: %w", readout.ErrBadRow, row[3], err)
	}
	g := Row{GapID: row[0], Subject: row[1], Field: row[2], Eligible: eligible, Kind: row[4], Arm: row[5], Status: row[6]}
	if mask {
		g.Subject = llm.MaskValue(g.Subject)
	}
	return g, nil
}

func EncodeCursor(gapID string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(gapID))
}

func DecodeCursor(cursor string) (string, error) {
	if cursor == "" {
		return "", nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil || !gapIDPattern.Match(raw) {
		return "", &dataset.FieldError{Field: "cursor", Reason: "is not a cursor from this API"}
	}
	return string(raw), nil
}
