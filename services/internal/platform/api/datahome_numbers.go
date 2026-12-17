package api

import (
	"context"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

func nonZero[T int | int64 | float64](v T) *T {
	if v == 0 {
		return nil
	}
	return &v
}

func convertNumbers(n home.Numbers) *gen.FamilyNumbers {
	out := &gen.FamilyNumbers{Rows: n.Rows, Trimmed: nonZero(n.Trimmed), Largest: optional(n.Largest), From: optional(n.From), To: optional(n.To), FromBy: optional(n.FromBy), ToBy: optional(n.ToBy)}
	out.Tables = make([]struct {
		Cells   *int64  `json:"cells,omitempty"`
		Dataset string  `json:"dataset"`
		Filled  *int64  `json:"filled,omitempty"`
		From    *string `json:"from,omitempty"`
		Kind    *string `json:"kind,omitempty"`
		Noun    string  `json:"noun"`
		Rows    int64   `json:"rows"`
		To      *string `json:"to,omitempty"`
	}, len(n.Tables))
	for i, t := range n.Tables {
		row := &out.Tables[i]
		row.Dataset, row.Noun, row.Rows, row.Kind = t.Dataset, t.Noun, t.Rows, optional(t.Role)
		row.Filled, row.Cells, row.From, row.To = &n.Tables[i].Filled, &n.Tables[i].Cells, optional(t.From), optional(t.To)
	}
	return out
}

// readTiming reads every version of each family table, one query per table, and the times they kept.
func (s *Server) readTiming(ctx context.Context, f home.Family, mined business.Stored) (*gen.LoadTiming, error) {
	versions := map[string][]dataset.Dataset{}
	for i := range f.Members {
		id := f.Members[i].Dataset
		all, err := s.deps.DatasetVersions.ListDatasetVersions(ctx, id)
		if err != nil {
			return nil, err
		}
		versions[id] = all
	}
	t := home.BuildTiming(f, versions, mined, s.deps.Now().UTC())
	out := &gen.LoadTiming{First: convertLoad(t.First), Latest: convertLoad(t.Latest)}
	out.Tables = make([]struct {
		Dataset       string `json:"dataset"`
		FirstSeconds  int64  `json:"firstSeconds"`
		FirstVersion  int    `json:"firstVersion"`
		LatestSeconds int64  `json:"latestSeconds"`
		LatestVersion int    `json:"latestVersion"`
	}, len(t.Tables))
	for i, tb := range t.Tables {
		row := &out.Tables[i]
		row.Dataset, row.FirstVersion, row.LatestVersion, row.FirstSeconds, row.LatestSeconds = tb.Dataset, tb.FirstVersion, tb.LatestVersion, tb.FirstSeconds, tb.LatestSeconds
	}
	return out, nil
}

func convertLoad(l *home.LoadTime) *gen.LoadTime {
	if l == nil {
		return nil
	}
	out := &gen.LoadTime{Dataset: l.Dataset, Version: l.Version, Rows: l.Rows, WallSeconds: l.WallSeconds, WaitSeconds: l.WaitSeconds,
		CostUsd: l.CostUSD, Recorded: l.Recorded, Running: l.Running, Steps: make([]gen.StepTime, 0, len(l.Steps))}
	for i := range l.Steps {
		st := &l.Steps[i]
		out.Steps = append(out.Steps, gen.StepTime{Step: st.Step, State: st.State, Seconds: st.Seconds, Source: optional(st.Source), Reason: optional(st.Reason),
			ExpectedSeconds: nonZero(st.ExpectedSeconds), TimeoutSeconds: nonZero(st.TimeoutSeconds), WaitedSeconds: nonZero(st.WaitedSeconds),
			Rows: nonZero(st.Rows), CostUsd: nonZero(st.CostUSD), EstimateUsd: nonZero(st.EstimateUSD), Runs: nonZero(st.Runs)})
	}
	return out
}
