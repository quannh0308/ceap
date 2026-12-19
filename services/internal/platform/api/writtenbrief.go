package api

import (
	"context"

	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/understand/writeup"
)

// WriteupDeps are the parts of CEAP's brief. A nil part does nothing: the route answers 501 and the hourly sweep
// writes no snapshot. Compose is the refreshHome switch, off until the composer lands.
type WriteupDeps struct {
	Briefs   BriefSource
	Composer writeup.Composer
	Built    writeup.SnapshotWriter
	Runs     writeup.SnapshotWriter
	Domains  writeup.DomainSetter
	Compose  bool
}

// BriefSource reads the brief of a family's current state in the API's shape; false when none is written yet.
type BriefSource interface {
	ReadWrittenBrief(ctx context.Context, family string) (gen.WrittenBrief, bool, error)
}

// GetWrittenBrief reads CEAP's brief of a family.
func (s *Server) GetWrittenBrief(ctx context.Context, req gen.GetWrittenBriefRequestObject) (gen.GetWrittenBriefResponseObject, error) {
	f, _, err := s.loadFamily(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	if s.deps.Writeup.Briefs == nil {
		return gen.GetWrittenBrief501JSONResponse{NotImplementedJSONResponse: notBuilt("CEAP's brief")}, nil
	}
	b, found, err := s.deps.Writeup.Briefs.ReadWrittenBrief(ctx, f.ID)
	if err != nil {
		return nil, err
	}
	if !found {
		return gen.GetWrittenBrief404JSONResponse{NotFoundJSONResponse: gen.NotFoundJSONResponse{Code: "not_found", Message: "CEAP has not written the brief of this family yet"}}, nil
	}
	return gen.GetWrittenBrief200JSONResponse(b), nil
}

func notBuilt(what string) gen.NotImplementedJSONResponse {
	return gen.NotImplementedJSONResponse{Code: "not_implemented", Message: what + " is in the contract and not built yet"}
}

// writeSnapshots writes the built and runs snapshots of a family from the hourly sweep; each part that is not wired
// writes nothing.
func (s *Server) writeSnapshots(ctx context.Context, family string) error {
	for _, w := range []writeup.SnapshotWriter{s.deps.Writeup.Built, s.deps.Writeup.Runs} {
		if w == nil {
			continue
		}
		if err := w.Write(ctx, family); err != nil {
			return err
		}
	}
	return nil
}

// composeBrief writes the brief of a family after a refreshHome, only when the switch is on.
func (s *Server) composeBrief(ctx context.Context, family string) error {
	if !s.deps.Writeup.Compose || s.deps.Writeup.Composer == nil {
		return nil
	}
	return s.deps.Writeup.Composer.Compose(ctx, family)
}
