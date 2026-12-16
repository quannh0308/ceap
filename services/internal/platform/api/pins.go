package api

import (
	"context"
	"fmt"

	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/athenarun"
	"github.com/quannh0308/ceap/services/internal/prove/pin"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

var jobPages = map[string][2]string{
	"ingest": {"Tables and links", "details/tables"}, "profile": {"Columns and checks", "details/columns"},
	"checks": {"Quality", "quality"}, "rollup": {"Quality", "quality"}, "mine": {"Summary", ""},
	"brain": {"Recipe, and Train again from this recipe", "brain"}, "home": {"Actions", "actions"}, "brief": {"Brief", "brief"},
}

func (s *Server) GetPin(ctx context.Context, req gen.GetPinRequestObject) (gen.GetPinResponseObject, error) {
	if s.deps.Pins == nil {
		return nil, ErrPinsOff
	}
	p, err := s.pinWriter(home.Family{}).Read(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	return gen.GetPin200JSONResponse(convertPin(&p)), nil
}

func (s *Server) RerunPin(ctx context.Context, req gen.RerunPinRequestObject) (gen.RerunPinResponseObject, error) {
	w := s.pinWriter(home.Family{})
	if s.deps.Pins == nil || w.Runner == nil {
		return nil, ErrPinsOff
	}
	got, err := w.Rerun(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	rows, pinned := firstRows(got.Rows), firstRows(got.Pinned)
	return gen.RerunPin200JSONResponse(gen.PinRerun{Id: req.Id, Same: got.Same, Result: rows, Pinned: &pinned, QueryId: optional(got.QueryID), Sql: optional(got.SQL), RanAt: &got.RanAt}), nil
}

func convertPin(p *pin.Pin) gen.Pin {
	out := gen.Pin{Id: p.ID, Kind: p.Kind, Label: optional(p.Label), Value: p.Value, Sql: optional(p.SQL), QueryId: optional(p.QueryID),
		Job: optional(p.Job), RunId: optional(p.RunID), Output: optional(p.Output), Formula: optional(p.Formula)}
	if !p.RanAt.IsZero() {
		out.RanAt = &p.RanAt
	}
	if len(p.Reads) > 0 {
		reads := make([]gen.PinRead, 0, len(p.Reads))
		for _, r := range p.Reads {
			reads = append(reads, gen.PinRead{Dataset: r.Dataset, Version: r.Version, Snapshot: optional(r.Snapshot)})
		}
		out.Reads = &reads
	}
	if p.Result != nil {
		rows := firstRows(p.Result)
		out.Result = &rows
	}
	if p.Spilled != nil {
		out.Spilled = &gen.PinSpill{Key: p.Spilled.Key, Size: p.Spilled.Size, Rows: p.Spilled.Rows}
	}
	if len(p.Inputs) > 0 {
		out.Inputs = &p.Inputs
	}
	if len(p.Params) > 0 {
		out.Params = &p.Params
	}
	if page, ok := jobPages[p.Job]; ok && p.Params["family"] != "" {
		out.Links = &[]gen.PinLink{{Label: page[0], To: fmt.Sprintf("/data/%s/%s", p.Params["family"], page[1])}}
	}
	if p.Job == monitorJobLabel && p.Params["ref"] != "" {
		out.Links = &[]gen.PinLink{{Label: "the model health this monitor run wrote", To: "/models/" + p.Params["ref"] + "/health"}}
	}
	return out
}

// firstRows keeps at most the first 100 data rows of a result: no answer holds more, and a pin keeps the rest in its spill.
func firstRows(rows [][]string) [][]string {
	if rows == nil {
		return [][]string{}
	}
	return rows[:min(len(rows), athenarun.MaxRows)]
}
