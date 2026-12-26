package api

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/access"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
	"github.com/quannh0308/ceap/services/internal/understand/findings"
	"github.com/quannh0308/ceap/services/internal/understand/home"
	"github.com/quannh0308/ceap/services/internal/understand/timeline"
)

// Understanding steps the hourly sweep can start for a family.
const (
	StepCube      = "cube"
	StepQuestions = "questions"
	StepModels    = "models"
)

type understandAllEvent struct {
	UnderstandAll string `json:"understandAll"`
}

// UnderstoodStart is one family the sweep moved on: the step it started.
type UnderstoodStart struct {
	Family, Step string
}

// UnderstandAll is the hourly sweep: every ready family whose story member never got its cube gets one, and every
// family with a built cube and no current questions gets them asked in the background. A version loaded before the
// ingest ran these steps catches up here, and a failed or running step is left alone.
func (s *Server) UnderstandAll(ctx context.Context) error {
	ctx = withTrigger(ctx, timeline.TriggerSweep)
	started, err := s.understandMissing(ctx)
	for _, x := range started {
		slog.InfoContext(ctx, "understanding started", "family", x.Family, "step", x.Step)
	}
	return err
}

func (s *Server) understandMissing(ctx context.Context) ([]UnderstoodStart, error) {
	if s.deps.Catalog == nil || s.deps.Home.Blobs == nil {
		return nil, nil
	}
	mains, err := s.readyFamilies(ctx)
	if err != nil {
		return nil, err
	}
	var out []UnderstoodStart
	var errs []error
	defer s.writeSnapshotsUntilDeadline(ctx, mains)
	for _, id := range mains {
		s.correctUnits(ctx, id)
		step, err := s.understandFamily(ctx, id)
		if err != nil {
			errs = append(errs, err)
			slog.WarnContext(ctx, "understanding did not start", "family", id, "error", err)
			continue
		}
		if step != "" {
			out = append(out, UnderstoodStart{Family: id, Step: step})
		}
	}
	return out, errors.Join(errs...)
}

// snapshotMargin is the time the sweep leaves before its deadline; a snapshot is one Athena query of a few seconds,
// and a cold brief read up to about 15 seconds.
const snapshotMargin = 35 * time.Second

// writeSnapshotsUntilDeadline writes the built and runs snapshots of the families in turn and stops near the deadline;
// a family written today is skipped, so the next hour goes on from where this one stopped.
func (s *Server) writeSnapshotsUntilDeadline(ctx context.Context, families []string) {
	deadline, bounded := ctx.Deadline()
	for _, id := range families {
		if bounded && time.Until(deadline) < snapshotMargin {
			slog.InfoContext(ctx, "the brief snapshots wait for the next sweep", "from", id)
			return
		}
		s.warmExpected(ctx, id)
		if err := s.writeSnapshots(ctx, id); err != nil {
			slog.WarnContext(ctx, "writing the brief snapshots failed", "family", id, "error", err)
		}
		s.warmBrief(ctx, id)
	}
}

// warmExpected keeps the blanks each member leaves by design, so the Pipeline and Home read them before anyone opens
// the data home, which is the only page that scans for them.
func (s *Server) warmExpected(ctx context.Context, id string) {
	if s.deps.Home.Blobs == nil || s.deps.Profiles == nil {
		return
	}
	f, _, err := s.loadFamily(ctx, id)
	if err != nil {
		slog.WarnContext(ctx, "reading the family ahead of its pipeline failed", "family", id, "error", err)
		return
	}
	s.expectedRows(context.WithValue(ctx, scanKey{}, sweepWait), f)
}

// warmBrief reads a family's brief once, so its cost is kept before an owner opens the page: a cold cost read lists
// every Glue job's runs and took 14 s on an 8-table family. The cost cache holds it for 3 hours and the sweep runs hourly.
// A family with no brief, or a brief of an older state, gets it written here, so no page waits on an ingest refresh
// that never came.
func (s *Server) warmBrief(ctx context.Context, id string) {
	b := s.deps.Writeup.Briefs
	if b == nil {
		return
	}
	brief, found, err := b.ReadWrittenBrief(ctx, id)
	if err != nil {
		slog.WarnContext(ctx, "reading the brief ahead of its readers failed", "family", id, "error", err)
		return
	}
	if found && !brief.Stale && !s.briefWaiting(ctx, id) && !s.measuredSince(ctx, id, brief.WrittenAt) {
		return
	}
	if err := s.composeBrief(ctx, id); err != nil {
		slog.WarnContext(ctx, "writing CEAP's brief failed", "family", id, "error", err)
	}
}

// briefWaiting is whether the family's brief was written before a part it reads was ready, such as the questions.
func (s *Server) briefWaiting(ctx context.Context, id string) bool {
	w := s.deps.Writeup.Writer
	if w == nil || w.Blobs == nil {
		return false
	}
	why, err := w.Waiting(ctx, id)
	if err != nil {
		slog.WarnContext(ctx, "reading whether the brief waits failed", "family", id, "error", err)
	}
	return why != ""
}

// readyFamilies are the main tables of the families with a ready, confirmed version.
func (s *Server) readyFamilies(ctx context.Context) ([]string, error) {
	reach := access.ReachOf(ctx)
	datasets, err := s.deps.Catalog.ListDatasets(ctx, reach)
	if err != nil {
		return nil, err
	}
	places, err := s.placeTables(ctx, reach, datasets)
	if err != nil {
		return nil, err
	}
	var mains []string
	for i := range datasets {
		if d := &datasets[i]; d.Status == dataset.StatusReady && d.Schema.Status == dataset.SchemaConfirmed {
			mains = append(mains, mainOf(places, d.ID))
		}
	}
	slices.Sort(mains)
	return slices.Compact(mains), nil
}

// understandFamily starts the first missing step of one family, or none. A family that holds members its main table's
// mining never read is mined again first, so a table that came later joins its family.
func (s *Server) understandFamily(ctx context.Context, id string) (string, error) {
	if again, err := s.reassemble(ctx, id); err != nil || again {
		return StepMembers, err
	}
	f, _, err := s.loadFamily(ctx, id)
	if errors.Is(err, dataset.ErrNotFound) || errors.Is(err, business.ErrNoReadyVersion) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	s.revisePersonalTags(ctx, f)
	p, ok, err := s.storyMember(ctx, f)
	if err != nil || !ok {
		return "", err
	}
	st, found, err := cube.ReadState(ctx, s.deps.Home.Blobs, p.Dataset, p.Version)
	if err != nil {
		return "", err
	}
	if needsCube(st, found, p) || decimalPlaces(st, p, f) {
		if !s.hasCubeJob() {
			return "", nil
		}
		_, _, err := s.startCube(ctx, p)
		return StepCube, err
	}
	if st.Status != cube.StatusBuilt {
		return "", nil
	}
	return s.afterCube(ctx, f, p, st)
}

// afterCube moves a family on once its cube is built: it closes the cube step, tells each other member's own story,
// runs once more a model that failed once, and asks the questions the cube has none of.
func (s *Server) afterCube(ctx context.Context, f home.Family, p cube.Plan, st cube.State) (string, error) {
	s.closeCubeStep(ctx, p, st)
	s.tellMemberStories(ctx, f)
	if retry, err := s.retryFailedModels(ctx, p); err != nil || retry {
		return StepModels, err
	}
	if s.deps.AskLater == nil {
		return "", nil
	}
	current, err := s.hasCurrentQuestions(ctx, f, p, st)
	if err != nil || current {
		return "", err
	}
	return StepQuestions, s.deps.AskLater.AskFamilyLater(ctx, f.ID)
}

// needsCube is whether the story member's cube was never built, was skipped by a load that found no shape the story
// member has now, or was built on another time than its plan reads now.
func needsCube(st cube.State, found bool, p cube.Plan) bool {
	return !found || st.Status == cube.StatusSkipped || st.Status == cube.StatusBuilt && p.TimeFrom != nil && !st.ReadsTimeOf(p)
}

// decimalPlaces is whether a built trip cube wrote its place ids as decimal text, such as 161.0 for a zone id read
// as a double, so no zone lookup names them until the cube is built again.
func decimalPlaces(st cube.State, p cube.Plan, f home.Family) bool {
	if st.Status != cube.StatusBuilt || p.Shape != cube.ShapeTrip || p.Place == "" || st.PlaceIDs != "" {
		return false
	}
	c, ok := f.Table(p.Dataset).Column(p.Place)
	t := strings.ToLower(c.Type)
	return ok && (strings.Contains(t, "double") || strings.Contains(t, "float") || strings.Contains(t, "decimal"))
}

// hasCurrentQuestions is whether the family's questions for its role were asked by this engine on this build of the cube.
func (s *Server) hasCurrentQuestions(ctx context.Context, f home.Family, p cube.Plan, st cube.State) (bool, error) {
	picked, err := s.readRole(ctx, f.ID)
	if err != nil {
		return false, err
	}
	role, _ := cube.PickRole(p.Shape, picked, cube.RolesOf(p, isShop(f)))
	var qs *cube.Questions
	pk, sk := askedKey(p, role.ID)
	if err := readBlobInto(ctx, s, pk, sk, &qs); err != nil {
		return false, err
	}
	return qs != nil && qs.Format == cube.EngineFormat && qs.CubeAt == st.At, nil
}

// closeCubeStep ends a cube step the timeline still shows running when the cube was built since it started, so a
// build whose end event was missed does not read as still working.
func (s *Server) closeCubeStep(ctx context.Context, p cube.Plan, st cube.State) {
	built, err := time.Parse(time.RFC3339, st.At)
	if s.deps.Timeline == nil || err != nil {
		return
	}
	marks, err := s.deps.Timeline.ReadMarks(ctx, p.Dataset, p.Version)
	if err != nil {
		return
	}
	for i := range marks {
		if m := &marks[i]; m.Step == timeline.StepCube && m.LastStarted.After(m.EndedAt) && !built.Before(m.LastStarted.Truncate(time.Second)) {
			if err := s.deps.Timeline.Finish(ctx, p.Dataset, p.Version, timeline.StepCube, "", built); err != nil {
				slog.WarnContext(ctx, "the timeline missed a mark", "dataset", p.Dataset, "version", p.Version, "error", err)
			}
		}
	}
}

// retryFailedModels runs the models of the shown version once more when a model's newest run on it failed for the
// first time, such as two runs that raced to make the same result table. A model that failed twice is left alone, and
// the retry names the failed run, so a later sweep that sends it again starts nothing.
func (s *Server) retryFailedModels(ctx context.Context, p cube.Plan) (bool, error) {
	lister, ok := s.deps.Home.Blobs.(findings.RunLister)
	if !ok || s.deps.Events == nil {
		return false, nil
	}
	runs, err := findings.ReadRuns(ctx, lister, p.Dataset, p.Version)
	if err != nil {
		return false, err
	}
	for _, r := range findings.Newest(runs) {
		if r.State == findings.StateFailed && failures(runs, r.Finder) == 1 {
			return true, s.sendCubeReady(ctx, p, "retry-"+r.RunID)
		}
	}
	return false, nil
}

func failures(runs []findings.Run, finder string) int {
	n := 0
	for _, r := range runs {
		if r.Finder == finder && r.State == findings.StateFailed {
			n++
		}
	}
	return n
}
