package api

import (
	"context"
	"log/slog"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
	"github.com/quannh0308/ceap/services/internal/understand/timeline"
)

// understandAfterConfirm goes on with the understanding once a person confirms the columns. A first confirm starts the
// step that is missing now, so the person does not wait for the hourly sweep. A correction of what CEAP accepted on its
// own builds the summary table again, and the models, the story and the brief follow the new table as after an upload.
func (s *Server) understandAfterConfirm(ctx context.Context, id string, version int, before, after dataset.Schema) {
	if !before.AcceptedByCEAP() {
		s.pointStep(ctx, id, version, timeline.StepAccept, timeline.TriggerPerson, "confirmed by a person")
		s.startMissingStep(ctx, id)
		return
	}
	if !dataset.Corrects(before, after) {
		s.pointStep(ctx, id, version, timeline.StepCorrect, timeline.TriggerPerson, "confirmed what CEAP read")
		return
	}
	s.pointStep(ctx, id, version, timeline.StepCorrect, timeline.TriggerPerson, "corrected what CEAP read")
	if err := s.rebuildCube(ctx, id); err != nil {
		slog.WarnContext(ctx, "building the summary table again after a correction failed", "dataset", id, "error", err)
	}
}

func (s *Server) startMissingStep(ctx context.Context, id string) {
	if s.deps.Catalog == nil || s.deps.Home.Blobs == nil {
		return
	}
	if _, err := s.understandFamily(ctx, id); err != nil {
		slog.WarnContext(ctx, "the understanding did not go on after the confirm", "dataset", id, "error", err)
	}
}

// rebuildCube builds the story member's cube again, unless it is being built.
func (s *Server) rebuildCube(ctx context.Context, id string) error {
	if !s.hasCubeJob() {
		return nil
	}
	f, _, err := s.loadFamily(ctx, id)
	if err != nil {
		return err
	}
	p, ok, err := s.storyMember(ctx, f)
	if err != nil || !ok {
		return err
	}
	st, found, err := cube.ReadState(ctx, s.deps.Home.Blobs, p.Dataset, p.Version)
	if err != nil || found && st.Running(s.deps.Now()) {
		return err
	}
	_, _, err = s.startCube(ctx, p)
	return err
}
