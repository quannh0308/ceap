package api

import (
	"context"
	"fmt"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/understand/timeline"
)

// GetDatasetTimeline reads a version's path from the upload to the written brief. It only reads: no step starts here.
func (s *Server) GetDatasetTimeline(ctx context.Context, req gen.GetDatasetTimelineRequestObject) (gen.GetDatasetTimelineResponseObject, error) {
	d, err := s.readTimelineVersion(ctx, req.Id, req.Params.Version)
	if err != nil {
		return nil, err
	}
	var marks []timeline.Mark
	if s.deps.Timeline != nil {
		if marks, err = s.deps.Timeline.ReadMarks(ctx, d.ID, d.Version); err != nil {
			return nil, err
		}
	}
	return gen.GetDatasetTimeline200JSONResponse(convertTimeline(timeline.Build(d, marks, s.deps.Now().UTC()))), nil
}

func (s *Server) readTimelineVersion(ctx context.Context, id string, version *int) (dataset.Dataset, error) {
	if err := dataset.ValidateDatasetID(id); err != nil {
		return dataset.Dataset{}, err
	}
	if version == nil {
		return dataset.ReadDataset(ctx, s.deps.Datasets, id)
	}
	return s.deps.Datasets.GetDatasetVersion(ctx, id, *version)
}

func convertTimeline(t timeline.Timeline) gen.DatasetTimeline {
	out := gen.DatasetTimeline{Id: t.Dataset, Version: t.Version, State: gen.DatasetTimelineState(t.State), Words: describeTimeline(t),
		Waiting: optionalText(t.Waiting), Failure: optionalText(t.Failure), UploadedAt: optionalTime(t.UploadedAt), UnderstoodAt: optionalTime(t.UnderstoodAt),
		Seconds: t.Seconds, Steps: make([]gen.TimelineStep, len(t.Rows))}
	for i := range t.Rows {
		r := &t.Rows[i]
		out.Steps[i] = gen.TimelineStep{Step: r.Step, Name: r.Name, State: gen.TimelineStepState(r.State), Trigger: gen.TimelineStepTrigger(r.Trigger),
			Outcome: optionalText(r.Outcome), StartedAt: optionalTime(r.StartedAt), EndedAt: optionalTime(r.EndedAt), Seconds: r.Seconds}
	}
	return out
}

func optionalTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	u := t.UTC()
	return &u
}

// describeTimeline is the one sentence the Pipeline tab shows.
func describeTimeline(t timeline.Timeline) string {
	spent := describeSeconds(t.Seconds)
	switch t.State {
	case timeline.Understood:
		return "From upload to understood: " + spent
	case timeline.WaitingFor:
		return fmt.Sprintf("Waiting for a person, %s after the upload: %s", spent, t.Waiting)
	case timeline.Failed:
		return fmt.Sprintf("CEAP stopped, %s after the upload: %s failed", spent, lowerFirst(failedName(t)))
	}
	for i := range t.Rows {
		if r := &t.Rows[i]; r.State == timeline.StateRunning {
			return fmt.Sprintf("CEAP is still working, %s after the upload. Now: %s", spent, lowerFirst(r.Name))
		}
	}
	return fmt.Sprintf("CEAP is still working, %s after the upload", spent)
}

func failedName(t timeline.Timeline) string {
	for i := range t.Rows {
		if t.Rows[i].State == timeline.StateFailed {
			return t.Rows[i].Name
		}
	}
	return "a step"
}

// describeSeconds says a span in seconds under a minute, in minutes under two hours, else in hours and minutes.
func describeSeconds(n int) string {
	switch {
	case n < 60:
		return fmt.Sprintf("%d s", n)
	case n < 2*3600:
		return fmt.Sprintf("%d min", (n+30)/60)
	}
	m := (n + 30) / 60
	return fmt.Sprintf("%d h %d min", m/60, m%60)
}
