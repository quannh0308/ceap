package api

import (
	"context"
	"log/slog"

	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/understand/built"
	"github.com/quannh0308/ceap/services/internal/understand/domain"
	"github.com/quannh0308/ceap/services/internal/understand/home"
	"github.com/quannh0308/ceap/services/internal/understand/timeline"
	"github.com/quannh0308/ceap/services/internal/understand/writeup"
)

// WriteupDeps are the parts of CEAP's brief. A nil part does nothing: the route answers 501 and the hourly sweep
// writes no snapshot. Compose is the refreshHome switch, off until the composer lands.
type WriteupDeps struct {
	Briefs   BriefSource
	Composer writeup.Composer
	Built    writeup.SnapshotWriter
	// Snapshots is the built snapshot; the server gives it its family and flows readers and sets Built to it.
	Snapshots *built.Snapshots
	Runs      writeup.SnapshotWriter
	Domains   writeup.DomainSetter
	Compose   bool
	// Writer is the composer; the server gives it its readers and sets Briefs, Composer and Domains from it.
	Writer *writeup.Writer
	// Domain is the domain step, run before each brief rebuild.
	Domain *domain.Step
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
	s.recordSurfaceCheck(ctx, f.ID, "brief", "CEAP's brief", briefHits(f, &b))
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

// refreshWritten rewrites the story, what the models found and CEAP's brief of a family; a failure leaves the old text.
func (s *Server) refreshWritten(ctx context.Context, f home.Family) {
	if _, _, err := s.familyStory(ctx, f); err != nil {
		slog.WarnContext(ctx, "telling the story failed", "dataset", f.ID, "error", err)
	}
	s.tellMemberStories(ctx, f)
	if err := s.refreshFindings(ctx, f); err != nil {
		slog.WarnContext(ctx, "reading what the models found failed", "dataset", f.ID, "error", err)
	}
	if err := s.runDomainStep(ctx, f); err != nil {
		slog.WarnContext(ctx, "reading the domain failed", "dataset", f.ID, "error", err)
	}
	if err := s.writeSnapshots(ctx, f.ID); err != nil {
		slog.WarnContext(ctx, "writing the brief snapshots failed", "dataset", f.ID, "error", err)
	}
	if err := s.composeBrief(ctx, f.ID); err != nil {
		slog.WarnContext(ctx, "writing CEAP's brief failed", "dataset", f.ID, "error", err)
	}
	if b := s.deps.Writeup.Briefs; b != nil {
		if _, _, err := b.ReadWrittenBrief(ctx, f.ID); err != nil {
			slog.WarnContext(ctx, "reading CEAP's brief ahead of its readers failed", "dataset", f.ID, "error", err)
		}
	}
}

// composeBrief writes the brief of a family after a refreshHome, only when the switch is on.
func (s *Server) composeBrief(ctx context.Context, family string) error {
	if !s.deps.Writeup.Compose || s.deps.Writeup.Composer == nil {
		return nil
	}
	defer s.timeStep(ctx, family, timeline.StepBrief)()
	return s.deps.Writeup.Composer.Compose(ctx, family)
}
