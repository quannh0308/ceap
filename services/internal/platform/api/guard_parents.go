package api

import (
	"context"
	"errors"

	"github.com/quannh0308/ceap/services/internal/platform/access"
	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/store"
	"github.com/quannh0308/ceap/services/internal/prove/pin"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

// ObjectsOf finds the objects a child record hangs off, so the guard decides on them: nil means not found.
func (s *Server) ObjectsOf(ctx context.Context, kind, id string) ([]access.Object, error) {
	switch kind {
	case "run":
		r, err := s.deps.Runs.GetRun(ctx, id)
		if errors.Is(err, store.ErrRunNotFound) {
			return nil, nil
		}
		return []access.Object{{Kind: "program", ID: r.ProgramID}}, err
	case "connector-run":
		if s.deps.Connectors.Runs == nil {
			return nil, nil
		}
		rec, err := s.deps.Connectors.Runs.GetRun(ctx, id)
		if errors.Is(err, app.ErrRunNotFound) {
			return nil, nil
		}
		return []access.Object{{Kind: "dataset", ID: rec.DatasetID}}, err
	case "pin":
		return s.pinObjects(ctx, id)
	}
	return nil, nil
}

func (s *Server) pinObjects(ctx context.Context, id string) ([]access.Object, error) {
	if s.deps.Pins == nil {
		return nil, nil
	}
	p, err := s.pinWriter(home.Family{}).Read(ctx, id)
	if errors.Is(err, pin.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := make([]access.Object, 0, len(p.Reads))
	for _, r := range p.Reads {
		out = append(out, access.Object{Kind: "dataset", ID: r.Dataset})
	}
	if len(out) == 0 {
		return []access.Object{access.Root}, nil
	}
	return out, nil
}
