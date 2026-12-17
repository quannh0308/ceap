package api

import (
	"context"
	"slices"

	"github.com/quannh0308/ceap/services/internal/act/gap"
	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
)

func (s *Server) attachGaps(ctx context.Context, out *gen.Run, params gen.GetRunParams) error {
	mask, err := s.checkSubjectIsPII(ctx, out.ProgramId)
	if err != nil {
		return err
	}
	req := gap.PageRequest{RunID: out.RunId, MaskSubjects: mask}
	if params.Limit != nil {
		req.Limit = *params.Limit
	}
	if params.Cursor != nil {
		req.Cursor = *params.Cursor
	}
	page, err := gap.ReadPage(ctx, s.deps.Readouts.Queries, req)
	if err != nil {
		return err
	}
	gaps := make([]gen.GapRow, len(page.Gaps))
	for i, g := range page.Gaps {
		gaps[i] = gen.GapRow{GapId: g.GapID, Subject: g.Subject, Field: g.Field, Eligible: g.Eligible,
			Kind: optionalString(g.Kind), Arm: optionalString(g.Arm), Status: optionalString(g.Status)}
	}
	out.Gaps, out.NextCursor = &gaps, optionalString(page.NextCursor)
	return nil
}

func (s *Server) checkSubjectIsPII(ctx context.Context, programID string) (bool, error) {
	schema, ok, err := s.readProgramSchema(ctx, programID)
	if err != nil || !ok {
		return true, err
	}
	return len(schema.EntityKey) == 0 || slices.ContainsFunc(schema.EntityKey, func(c string) bool { return slices.Contains(schema.PIIColumns, c) }), nil
}

func (s *Server) readProgramSchema(ctx context.Context, programID string) (dataset.Schema, bool, error) {
	v, err := s.deps.Programs.GetLatestProgram(ctx, programID)
	if err != nil {
		return dataset.Schema{}, false, err
	}
	b, problems := program.ParseBundle([]byte(v.SpecYAML), []byte(v.GapsSQL))
	if len(problems) > 0 {
		return dataset.Schema{}, false, nil
	}
	d, err := dataset.ReadDataset(ctx, s.deps.Datasets, b.Spec.Dataset)
	if err != nil {
		return dataset.Schema{}, false, err
	}
	return d.Schema, true, nil
}

func optionalString(v string) *string {
	if v == "" {
		return nil
	}
	return &v
}

func convertColumns(columns []dataset.ColumnProfile) []gen.ColumnProfile {
	out := make([]gen.ColumnProfile, len(columns))
	for i := range columns {
		c := &columns[i]
		out[i] = gen.ColumnProfile{
			Name: c.Name, Type: c.Type, RowCount: c.RowCount, NullCount: c.NullCount,
			NonNullCount: c.NonNullCount, DistinctCount: c.DistinctCount,
			Min: c.Min, Max: c.Max, Mean: c.Mean, Masked: c.Masked, EstimateNote: optionalText(c.EstimateNote),
		}
		if !c.Masked {
			top := make([]gen.TopValue, len(c.TopValues))
			for j, v := range c.TopValues {
				top[j] = gen.TopValue{Value: v.Value, Count: v.Count}
			}
			out[i].TopValues = &top
			out[i].Histogram = convertHistogram(c.Charts)
		}
		if c.Charts != nil && len(c.Charts.RowsPerDay) > 0 {
			days := make([]gen.DayCount, len(c.Charts.RowsPerDay))
			for j, d := range c.Charts.RowsPerDay {
				days[j] = gen.DayCount{Day: d.Day, Count: d.Count}
			}
			out[i].RowsPerDay = &days
		}
	}
	return out
}

func convertHistogram(c *dataset.Charts) *gen.Histogram {
	if c == nil || c.Histogram == nil {
		return nil
	}
	h := c.Histogram
	return &gen.Histogram{Low: h.Low, High: h.High, Counts: append([]int64{}, h.Counts...), Below: h.Below, Above: h.Above, Empty: h.Empty}
}
