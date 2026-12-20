package api

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/athenarun"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
)

const (
	grainsPrefix = "CUBEGRAINS#"
	grainsPolls  = 60
	grainsPoll   = 250 * time.Millisecond
)

// cubeGrains are the grains a built cube holds rows for, read once per cube build and kept as a blob: a plan on a
// grain the cube never wrote would find nothing. It is nil when the grains cannot be read, so no grain is refused.
func (s *Server) cubeGrains(ctx context.Context, p *cube.Plan, at string) []string {
	pk, sk := grainsPrefix+p.Dataset, fmt.Sprintf("VERSION#%06d#%s", p.Version, at)
	var kept *[]string
	if err := readBlobInto(ctx, s, pk, sk, &kept); err == nil && kept != nil {
		return *kept
	}
	d := &s.deps.FreeAsk
	if d.Athena.Client == nil {
		return nil
	}
	sql := fmt.Sprintf(`SELECT DISTINCT grain FROM %q WHERE _dataset_version = %d`, cube.Table(p.Dataset), p.Version)
	id, err := d.Athena.Start(ctx, athenarun.Query{SQL: sql, Workgroup: d.Workgroup, Catalog: d.Catalog, Database: "ceap"})
	if err != nil {
		slog.WarnContext(ctx, "read the cube grains", "dataset", p.Dataset, "error", err)
		return nil
	}
	for range grainsPolls {
		res, done, err := d.Athena.Read(ctx, id)
		if err != nil {
			slog.WarnContext(ctx, "read the cube grains", "dataset", p.Dataset, "error", err)
			return nil
		}
		if done {
			return s.keepGrains(ctx, pk, sk, athenarun.Strings(res.Rows))
		}
		if err := dataset.SleepContext(ctx, grainsPoll); err != nil {
			return nil
		}
	}
	return nil
}

func (s *Server) keepGrains(ctx context.Context, pk, sk string, rows [][]string) []string {
	out := []string{}
	for _, r := range rows {
		if len(r) > 0 && r[0] != "" {
			out = append(out, r[0])
		}
	}
	slices.Sort(out)
	body, _ := json.Marshal(out)
	if err := s.deps.Home.Blobs.PutBlob(ctx, pk, sk, body, s.deps.Now()); err != nil {
		slog.WarnContext(ctx, "keep the cube grains", "error", err)
	}
	return out
}
