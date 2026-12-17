package api

import (
	"context"
	"fmt"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

func (s *Server) SetEmptyReading(ctx context.Context, req gen.SetEmptyReadingRequestObject) (gen.SetEmptyReadingResponseObject, error) {
	if req.Body == nil || s.deps.Home.Blobs == nil {
		return nil, fmt.Errorf("readings of %s: %w", req.Id, dataset.ErrInvalid)
	}
	f, _, err := s.loadFamily(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	found := false
	for _, r := range home.FindReadings(f) {
		found = found || (r.Dataset == req.Body.Dataset && r.Column == req.Body.Column)
	}
	if !found {
		return nil, &dataset.FieldError{Field: "column", Reason: "the family proposes no reading for " + req.Body.Dataset + "." + req.Body.Column}
	}
	if err := home.WriteChoice(ctx, s.deps.Home.Blobs, f.ID, req.Body.Dataset, req.Body.Column, req.Body.Meaning, s.deps.Now().UTC()); err != nil {
		return nil, err
	}
	if f.Readings == nil {
		f.Readings = map[string]string{}
	}
	f.Readings[req.Body.Dataset+":"+req.Body.Column] = req.Body.Meaning
	return gen.SetEmptyReading200JSONResponse{Readings: convertReadings(home.FindReadings(f))}, nil
}

func convertReadings(all []home.Reading) []gen.EmptyReading {
	out := make([]gen.EmptyReading, 0, len(all))
	for i := range all {
		r := &all[i]
		named := r.Named
		out = append(out, gen.EmptyReading{Dataset: r.Dataset, Column: r.Column, Reason: r.Reason, State: r.State, Empty: r.Empty, Named: &named})
	}
	return out
}

type notCollectedRow = struct {
	Column     string  `json:"column"`
	Dataset    string  `json:"dataset"`
	Filled     int64   `json:"filled"`
	Rows       int64   `json:"rows"`
	RowsBefore *int64  `json:"rowsBefore,omitempty"`
	Since      *string `json:"since,omitempty"`
}

func convertNotCollected(all []home.Absent) *[]notCollectedRow {
	if len(all) == 0 {
		return nil
	}
	out := make([]notCollectedRow, len(all))
	for i, a := range all {
		out[i] = notCollectedRow{Column: a.Column, Dataset: a.Dataset, Filled: a.Filled, Rows: a.Rows, RowsBefore: nonZero(a.RowsBefore), Since: optional(a.Since)}
	}
	return &out
}
