package api

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/quannh0308/ceap/services/internal/api/gen"
	"github.com/quannh0308/ceap/services/internal/check"
	"github.com/quannh0308/ceap/services/internal/dataset"
)

var ErrChecksNotConfigured = errors.New("this stage has no checks job")

func (s *Server) GetDatasetInsights(ctx context.Context, req gen.GetDatasetInsightsRequestObject) (gen.GetDatasetInsightsResponseObject, error) {
	d, err := dataset.ReadDataset(ctx, s.deps.Datasets, req.Id)
	if err != nil {
		return nil, err
	}
	all, err := s.readFindings(ctx, d)
	if err != nil {
		return nil, err
	}
	out := gen.DatasetInsights{
		Id: d.ID, Version: d.Version, Summary: summarizeDataset(d), Roles: convertRoles(d.Schema),
		ChecksRun: len(all), Findings: convertFindings(check.SelectFailing(all)),
	}
	return gen.GetDatasetInsights200JSONResponse(out), nil
}

func (s *Server) RunDatasetChecks(ctx context.Context, req gen.RunDatasetChecksRequestObject) (gen.RunDatasetChecksResponseObject, error) {
	d, err := dataset.ReadDataset(ctx, s.deps.Datasets, req.Id)
	if err != nil {
		return nil, err
	}
	if d.Status != dataset.StatusReady {
		return nil, &dataset.StatusError{ID: d.ID, Version: d.Version, Status: d.Status, Err: dataset.ErrNotReady}
	}
	if s.deps.Checks == nil {
		return nil, fmt.Errorf("run checks on %s: %w", d.ID, ErrChecksNotConfigured)
	}
	if err := s.deps.Checks.StartChecks(ctx, d.ID, d.Version); err != nil {
		return nil, err
	}
	return gen.RunDatasetChecks202JSONResponse{Id: d.ID, Version: d.Version}, nil
}

func (s *Server) readFindings(ctx context.Context, d dataset.Dataset) ([]check.Finding, error) {
	if s.deps.Findings == nil {
		return nil, nil
	}
	return s.deps.Findings.ListFindings(ctx, d.ID, d.Version)
}

func (s *Server) startChecksAfterConfirm(ctx context.Context, id string, version int) {
	if s.deps.Checks == nil {
		return
	}
	_ = s.deps.Checks.StartChecks(ctx, id, version)
}

func summarizeDataset(d dataset.Dataset) string {
	if d.Schema.Summary != "" {
		return d.Schema.Summary
	}
	text := fmt.Sprintf("%s rows and %d columns", formatRows(d.RowCount), d.ColumnCount)
	if len(d.Schema.EntityKey) > 0 {
		text += ", about each " + strings.ReplaceAll(strings.Join(d.Schema.EntityKey, " and "), "_", " ")
	}
	if d.Schema.TimeColumn != "" {
		text += ", dated by " + strings.ReplaceAll(d.Schema.TimeColumn, "_", " ")
	}
	return text + "."
}

func formatRows(n int64) string {
	s := fmt.Sprintf("%d", n)
	var b strings.Builder
	for i, r := range s {
		if i > 0 && n >= 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	return b.String()
}

func convertRoles(s dataset.Schema) gen.DatasetRoles {
	roles := gen.DatasetRoles{EntityKey: append([]string{}, s.EntityKey...), PersonalData: append([]string{}, s.PIIColumns...)}
	if s.TimeColumn != "" {
		roles.TimeColumn = &s.TimeColumn
	}
	return roles
}

func convertFindings(list []check.Finding) []gen.Finding {
	out := make([]gen.Finding, 0, len(list))
	for i := range list {
		f := &list[i]
		examples := make([]map[string]string, 0, len(f.Examples))
		examples = append(examples, f.Examples...)
		source := f.Source
		if source == "" {
			source = check.SourceBuiltIn
		}
		out = append(out, gen.Finding{
			CheckId: f.CheckID, Kind: gen.FindingKind(f.Kind), Column: f.Column, Explain: check.ExplainFinding(*f),
			Source: gen.FindingSource(source), Failing: f.Failing, Share: float32(f.Share), Examples: examples, Previous: f.Previous,
		})
	}
	return out
}
