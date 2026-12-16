package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/understand/check"
)

var ErrChecksStoreMissing = errors.New("this stage keeps no proposed checks")

var builtInExplains = map[string]string{
	"not_empty":    "Counts empty values in every column.",
	"unique_key":   "Counts rows whose key repeats, when the key is meant to be unique.",
	"non_negative": "Counts negative values in count, amount and price columns.",
	"pattern":      "Counts codes shaped unlike the column's usual codes.",
	"fresh":        "Checks that the newest date moved forward since the previous version.",
	"volume":       "Counts rows on days with an unusual number of rows.",
}

func (s *Server) ListDatasetChecks(ctx context.Context, req gen.ListDatasetChecksRequestObject) (gen.ListDatasetChecksResponseObject, error) {
	d, err := dataset.ReadDataset(ctx, s.deps.Datasets, req.Id)
	if err != nil {
		return nil, err
	}
	all, err := s.listChecks(ctx, d.ID)
	if err != nil {
		return nil, err
	}
	out := gen.DatasetChecks{Id: d.ID, BuiltIn: []gen.DatasetCheck{}, Proposed: []gen.DatasetCheck{}, Accepted: []gen.DatasetCheck{}}
	for _, kind := range check.BuiltInKinds {
		out.BuiltIn = append(out.BuiltIn, gen.DatasetCheck{CheckId: kind, Kind: gen.DatasetCheckKind(kind), Explain: builtInExplains[kind],
			Source: gen.DatasetCheckSource(check.SourceBuiltIn), Status: "built_in"})
	}
	for i := range all {
		switch all[i].Status {
		case check.StatusProposed:
			out.Proposed = append(out.Proposed, convertCheck(all[i]))
		case check.StatusAccepted:
			out.Accepted = append(out.Accepted, convertCheck(all[i]))
		}
	}
	return gen.ListDatasetChecks200JSONResponse(out), nil
}

func (s *Server) ReviewDatasetCheck(ctx context.Context, req gen.ReviewDatasetCheckRequestObject) (gen.ReviewDatasetCheckResponseObject, error) {
	if req.Body == nil {
		return nil, &dataset.FieldError{Field: "body", Reason: "is required"}
	}
	person, err := s.checkAppApprover(ctx)
	if err != nil {
		return nil, err
	}
	d, err := dataset.ReadDataset(ctx, s.deps.Datasets, req.Id)
	if err != nil {
		return nil, err
	}
	all, err := s.listChecks(ctx, d.ID)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(all, func(c check.Check) bool { return c.ID == req.CheckId })
	if i < 0 {
		return nil, fmt.Errorf("review check %s of %s: %w", req.CheckId, d.ID, check.ErrCheckNotFound)
	}
	columns, err := s.readColumnNames(ctx, d)
	if err != nil {
		return nil, err
	}
	reviewed, err := check.ReviewCheck(all[i], string(req.Body.Action), readEdit(req.Body), columns)
	if err != nil {
		return nil, err
	}
	if err := s.saveCheck(ctx, person, d.ID, reviewed); err != nil {
		return nil, err
	}
	return gen.ReviewDatasetCheck200JSONResponse(convertCheck(reviewed)), nil
}

func readEdit(b *gen.CheckReview) check.Edit {
	var e check.Edit
	if b.Rule != nil {
		e.Rule = *b.Rule
	}
	if b.Explain != nil {
		e.Explain = *b.Explain
	}
	if b.Kind != nil {
		e.Kind = string(*b.Kind)
	}
	return e
}

func (s *Server) MarkFindingExpected(ctx context.Context, req gen.MarkFindingExpectedRequestObject) (gen.MarkFindingExpectedResponseObject, error) {
	person, err := s.checkAppApprover(ctx)
	if err != nil {
		return nil, err
	}
	d, err := dataset.ReadDataset(ctx, s.deps.Datasets, req.Id)
	if err != nil {
		return nil, err
	}
	findings, err := s.readFindings(ctx, d)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(findings, func(f check.Finding) bool { return f.CheckID == req.CheckId })
	if i < 0 {
		return nil, fmt.Errorf("mark finding %s of %s: %w", req.CheckId, d.ID, check.ErrCheckNotFound)
	}
	f := findings[i]
	c := check.MarkExpected(f, "Marked as expected by "+person+": "+check.DescribeFinding(f, check.Context{RowNoun: d.Schema.RowNoun}))
	if err := s.saveCheck(ctx, person, d.ID, c); err != nil {
		return nil, err
	}
	return gen.MarkFindingExpected200JSONResponse(convertCheck(c)), nil
}

func (s *Server) listChecks(ctx context.Context, id string) ([]check.Check, error) {
	if s.deps.CheckStore == nil {
		return nil, nil
	}
	return s.deps.CheckStore.ListChecks(ctx, id)
}

func (s *Server) saveCheck(ctx context.Context, person, id string, c check.Check) error {
	if s.deps.CheckStore == nil {
		return ErrChecksStoreMissing
	}
	if err := s.deps.CheckStore.PutCheck(ctx, id, c); err != nil {
		return err
	}
	if s.deps.Audit == nil {
		return nil
	}
	return s.writeAudit(ctx, person, "check."+c.Status, id+"/"+c.ID)
}

func (s *Server) readColumnNames(ctx context.Context, d dataset.Dataset) ([]string, error) {
	if s.deps.Profiles == nil {
		return nil, nil
	}
	cols, err := s.deps.Profiles.ReadProfile(ctx, d.ID, d.Version)
	if err != nil {
		return nil, err
	}
	names := make([]string, len(cols))
	for i := range cols {
		names[i] = cols[i].Name
	}
	return names, nil
}

func convertCheck(c check.Check) gen.DatasetCheck {
	out := gen.DatasetCheck{CheckId: c.ID, Kind: gen.DatasetCheckKind(c.Kind), Column: c.Column, Explain: c.Explain,
		Source: gen.DatasetCheckSource(c.Source), Status: gen.DatasetCheckStatus(c.Status)}
	if c.Rule != "" {
		out.Rule = &c.Rule
	}
	if c.Covers != "" {
		out.Covers = &c.Covers
	}
	if c.Matches != nil {
		out.Matches, out.Rows = c.Matches, &c.Rows
	}
	return out
}

func mapCheckError(err error, body gen.Error) (int, gen.Error, bool) {
	switch {
	case errors.Is(err, check.ErrBadRule), errors.Is(err, check.ErrBadCheck):
		body.Code = "invalid_request"
		return http.StatusBadRequest, body, true
	case errors.Is(err, check.ErrCheckNotFound):
		body.Code = "not_found"
		return http.StatusNotFound, body, true
	}
	return 0, body, false
}
