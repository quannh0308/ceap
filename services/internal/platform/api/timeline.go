package api

import (
	"context"
	"log/slog"
	"slices"
	"strings"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/understand/home"
	"github.com/quannh0308/ceap/services/internal/understand/timeline"
)

type triggerKey struct{}

// withTrigger names what started the work this context runs, such as the hourly sweep.
func withTrigger(ctx context.Context, trigger string) context.Context {
	return context.WithValue(ctx, triggerKey{}, trigger)
}

// triggerOf is what started the work, an event unless a caller named another.
func triggerOf(ctx context.Context) string {
	if t, ok := ctx.Value(triggerKey{}).(string); ok && t != "" {
		return t
	}
	return timeline.TriggerEvent
}

type afterKey struct{}

// afterModels is the after value of the refresh the understand-with-models run sends when it ends.
const afterModels = "models"

func withAfter(ctx context.Context, after string) context.Context {
	if after == "" {
		return ctx
	}
	return context.WithValue(ctx, afterKey{}, after)
}

func afterOf(ctx context.Context) string {
	after, _ := ctx.Value(afterKey{}).(string)
	return after
}

type memberVersion struct {
	dataset string
	version int
}

// memberVersions are the versions a family step belongs to: each member of the family, or the dataset alone.
func (s *Server) memberVersions(ctx context.Context, id string) []memberVersion {
	if f, _, err := s.loadFamily(ctx, id); err == nil {
		return familyVersions(f)
	}
	d, err := dataset.ReadDataset(ctx, s.deps.Datasets, id)
	if err != nil {
		return nil
	}
	return []memberVersion{{d.ID, d.Version}}
}

func familyVersions(f home.Family) []memberVersion {
	out := make([]memberVersion, 0, len(f.Members))
	for _, m := range f.Members {
		out = append(out, memberVersion{m.Dataset, m.Version})
	}
	if len(out) == 0 && f.ID != "" {
		out = append(out, memberVersion{f.ID, f.Table(f.ID).Version})
	}
	return out
}

// mark writes one timeline mark on each version; a failed write is logged, so no step fails for its timeline.
func (s *Server) mark(ctx context.Context, versions []memberVersion, write func(timeline.Recorder, string, int) error) {
	for _, v := range versions {
		if err := write(s.deps.Timeline, v.dataset, v.version); err != nil {
			slog.WarnContext(ctx, "the timeline missed a mark", "dataset", v.dataset, "version", v.version, "error", err)
		}
	}
}

// beginStep marks a step's start on each version.
func (s *Server) beginStep(ctx context.Context, versions []memberVersion, step, trigger string) {
	if s.deps.Timeline == nil {
		return
	}
	at := s.deps.Now()
	s.mark(ctx, versions, func(r timeline.Recorder, id string, v int) error { return r.Begin(ctx, id, v, step, trigger, at) })
}

// finishStep marks a step's end on each version.
func (s *Server) finishStep(ctx context.Context, versions []memberVersion, step, outcome string) {
	if s.deps.Timeline == nil {
		return
	}
	at := s.deps.Now()
	s.mark(ctx, versions, func(r timeline.Recorder, id string, v int) error { return r.Finish(ctx, id, v, step, outcome, at) })
	if step == timeline.StepBrief {
		s.closeUnderstood(ctx, versions)
	}
}

// closeUnderstood keeps when each version was first understood, so a brief written later reads as a rerun.
func (s *Server) closeUnderstood(ctx context.Context, versions []memberVersion) {
	c, ok := s.deps.Timeline.(timeline.Closer)
	if !ok || s.deps.Datasets == nil {
		return
	}
	now := s.deps.Now().UTC()
	closed := ""
	s.mark(ctx, versions, func(r timeline.Recorder, id string, v int) error {
		marks, err := r.ReadMarks(ctx, id, v)
		if err != nil || slices.ContainsFunc(marks, func(m timeline.Mark) bool { return !m.UnderstoodAt.IsZero() }) {
			return err
		}
		d, err := s.deps.Datasets.GetDatasetVersion(ctx, id, v)
		if err != nil {
			return err
		}
		if t := timeline.Build(d, marks, now); t.State == timeline.Understood {
			closed = id
			return c.Close(ctx, id, v, t.UnderstoodAt)
		}
		return nil
	})
	if closed != "" {
		s.fileUnderstood(ctx, closed)
	}
}

// timeStep marks a family step's start, with the trigger the context names, and returns the call that marks its end.
func (s *Server) timeStep(ctx context.Context, id, step string) func() {
	if s.deps.Timeline == nil {
		return func() {}
	}
	versions := s.memberVersions(ctx, id)
	s.beginStep(ctx, versions, step, triggerOf(ctx))
	return func() { s.finishStep(ctx, versions, step, "") }
}

// pointStep marks a step that starts and ends at once on one version.
func (s *Server) pointStep(ctx context.Context, id string, version int, step, trigger, outcome string) {
	if s.deps.Timeline == nil {
		return
	}
	at := s.deps.Now()
	s.mark(ctx, []memberVersion{{id, version}}, func(r timeline.Recorder, id string, v int) error {
		return timeline.Point(ctx, r, id, v, step, trigger, outcome, at)
	})
}

const brainRecordPrefix = "BRAIN#"

// endFirstModel marks the end of a first model's Glue run on the newest version of its dataset; a first model learns
// on the version that just settled.
func (s *Server) endFirstModel(ctx context.Context, e GlueEndedEvent) {
	runs, ok := s.deps.Glue.(RunReader)
	if !ok || s.deps.Timeline == nil || e.JobName == "" || e.JobName != s.deps.Home.BrainJob {
		return
	}
	args, _, err := runs.RunArgs(ctx, e.JobName, e.JobRunID)
	if err != nil || !strings.HasPrefix(args["--cost_pk"], brainRecordPrefix) {
		return
	}
	d, err := dataset.ReadDataset(ctx, s.deps.Datasets, strings.TrimPrefix(args["--cost_pk"], brainRecordPrefix))
	if err != nil {
		return
	}
	s.finishStep(ctx, []memberVersion{{d.ID, d.Version}}, timeline.StepModel, strings.ToLower(e.State))
}
