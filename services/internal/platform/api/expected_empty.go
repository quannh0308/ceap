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
	expectedFormat = 4
	expectedWait   = 20 * time.Second
	// sweepWait is how long the hourly sweep lets one table's scan run: a series scan of 38 million weather readings
	// takes about 25 seconds, too long for a page read.
	sweepWait = 2 * time.Minute
)

type scanKey struct{}

// withExpectedScan lets a read scan a table version whose empties by design are not kept yet. Only the data home
// does, for at most expectedWait; every other page reads what is kept and never starts a query.
func withExpectedScan(ctx context.Context) context.Context {
	return context.WithValue(ctx, scanKey{}, expectedWait)
}

type expectedRecord struct {
	Format int          `json:"format"`
	Starts []cube.Start `json:"starts"`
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
	wait, ok := ctx.Value(scanKey{}).(time.Duration)
	if !ok {
		return expectedRecord{}, nil
	}
	scan, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	starts, err := cube.FindExpectedEmpty(scan, s.deps.Readouts.Queries, f.Table(id))
	if err != nil {
		return expectedRecord{}, err
	}
	rec = expectedRecord{Format: expectedFormat, Starts: starts}
	if rec.Starts == nil {
		rec.Starts = []cube.Start{}
	}
	if body, err = json.Marshal(rec); err != nil {
		return expectedRecord{}, err
	}
	return rec, s.deps.Home.Blobs.PutBlob(ctx, pk, sk, body, s.deps.Now())
}
