package api

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/quannh0308/ceap/services/internal/understand/cube"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

const (
	expectedPrefix = "EXPECTEDEMPTY#"
	// expectedFormat changes when the rules that find empties by design change, so old records are read again.
	expectedFormat = 3
	expectedWait   = 20 * time.Second
)

type scanKey struct{}

// withExpectedScan lets a read scan a table version whose empties by design are not kept yet. Only the data home
// does; every other page reads what is kept and never starts a query.
func withExpectedScan(ctx context.Context) context.Context {
	return context.WithValue(ctx, scanKey{}, true)
}

type expectedRecord struct {
	Format int          `json:"format"`
	Starts []cube.Start `json:"starts"`
	// Reversals are the negative rows of each money column with a reversal code and with none, by the column in words.
	Reversals map[string][2]int64 `json:"reversals,omitempty"`
}

// expectedRows are the blanks each member's source leaves by design. Each table version is scanned once and kept; a
// scan that fails or takes too long leaves the blanks as they are, and the next read tries again.
func (s *Server) expectedRows(ctx context.Context, f home.Family) []home.Explained {
	var out []home.Explained
	for _, m := range f.Members {
		rec, err := s.expectedStarts(ctx, f, m.Dataset, m.Version)
		if err != nil {
			slog.WarnContext(ctx, "find the empties by design failed", "dataset", m.Dataset, "error", err)
			continue
		}
		for _, x := range rec.Starts {
			out = append(out, home.Explained{Dataset: x.Dataset, Column: x.Column, Rows: x.Rows, Why: x.Text, Expected: true})
		}
	}
	return out
}

// keptReversals are a table version's kept reversal counts; it starts no scan.
func (s *Server) keptReversals(ctx context.Context, f home.Family, id string) map[string][2]int64 {
	rec, err := s.expectedStarts(ctx, f, id, f.Table(id).Version)
	if err != nil {
		return nil
	}
	return rec.Reversals
}

func (s *Server) expectedStarts(ctx context.Context, f home.Family, id string, version int) (expectedRecord, error) {
	pk, sk := expectedPrefix+id, fmt.Sprintf("VERSION#%06d", version)
	body, ok, err := s.deps.Home.Blobs.GetBlob(ctx, pk, sk)
	if err != nil {
		return expectedRecord{}, err
	}
	var rec expectedRecord
	if ok && json.Unmarshal(body, &rec) == nil && rec.Format == expectedFormat {
		return rec, nil
	}
	if ctx.Value(scanKey{}) == nil {
		return expectedRecord{}, nil
	}
	scan, cancel := context.WithTimeout(ctx, expectedWait)
	defer cancel()
	starts, err := cube.FindExpectedEmpty(scan, s.deps.Readouts.Queries, f.Table(id))
	if err != nil {
		return expectedRecord{}, err
	}
	reversals, err := cube.CountReversals(scan, s.deps.Readouts.Queries, f.Table(id))
	if err != nil {
		return expectedRecord{}, err
	}
	rec = expectedRecord{Format: expectedFormat, Starts: starts, Reversals: reversals}
	if rec.Starts == nil {
		rec.Starts = []cube.Start{}
	}
	if body, err = json.Marshal(rec); err != nil {
		return expectedRecord{}, err
	}
	return rec, s.deps.Home.Blobs.PutBlob(ctx, pk, sk, body, s.deps.Now())
}
