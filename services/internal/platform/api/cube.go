package api

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
	"github.com/quannh0308/ceap/services/internal/understand/home"
	"github.com/quannh0308/ceap/services/internal/understand/timeline"
)

const storyPrefix = "STORY#"

// CubeStarter starts the cube job on one plan with its workers and timeout.
type CubeStarter interface {
	StartCube(ctx context.Context, job string, plan cube.Plan, workers, minutes int) error
}

// CubePlanEvent is what the ingest workflow sends to plan the cube of a version.
type CubePlanEvent struct {
	ID      string `json:"id"`
	Version int    `json:"version"`
	// Family is set by the understand-with-models machine, so PickFinders can plan the family's customer profile.
	Family string `json:"family,omitempty"`
	// Trigger is what started the understand-with-models run: the cube event, the catch-up schedule or a person.
	Trigger string `json:"trigger,omitempty"`
}

// CubePlanResult is the plan, or why the version has no cube.
type CubePlanResult struct {
	Plan *cube.Plan `json:"plan,omitempty"`
	Skip string     `json:"skip,omitempty"`
}

// CubePlanner answers the ingest workflow's cube plan request.
type CubePlanner interface {
	PlanCube(ctx context.Context, e CubePlanEvent) (CubePlanResult, error)
}

type cubePlanEvent struct {
	CubePlan *CubePlanEvent `json:"cubePlan"`
}

// routeCubePlan answers a cube plan request with its result; handled is false for any other event.
func routeCubePlan(ctx context.Context, raw json.RawMessage, runs ScheduledRunner) (result any, handled bool, err error) {
	var e cubePlanEvent
	planner, ok := runs.(CubePlanner)
	if !ok || json.Unmarshal(raw, &e) != nil || e.CubePlan == nil {
		return nil, false, nil
	}
	out, err := planner.PlanCube(ctx, *e.CubePlan)
	return out, true, err
}

const noShape = "the columns fit no trip, customer, transaction, log or measurement shape, so CEAP tells no story for this table"

func (s *Server) cubeSources() business.Sources {
	return business.Sources{Versions: s.deps.DatasetVersions, Profiles: s.deps.Profiles}
}

func (s *Server) PlanCube(ctx context.Context, e CubePlanEvent) (CubePlanResult, error) {
	if err := dataset.ValidateDatasetID(e.ID); err != nil {
		return CubePlanResult{}, err
	}
	t, err := business.LoadVersion(ctx, s.cubeSources(), e.ID, e.Version)
	if err != nil {
		return CubePlanResult{}, err
	}
	p, ok := cube.BuildPlan(t)
	if !ok {
		return CubePlanResult{Skip: noShape}, nil
	}
	if f, _, err := s.loadFamily(ctx, e.ID); err == nil && f.Table(e.ID).Version == e.Version {
		linkTime(f, &p)
	}
	s.beginStep(ctx, []memberVersion{{p.Dataset, p.Version}}, timeline.StepCube, timeline.TriggerEvent)
	return CubePlanResult{Plan: &p}, nil
}

// storyMember is the family member whose cube tells the story: the largest with a shape. A log does not tell the story
// of a family whose other table holds an outcome, such as subscribers who churned beside a network log: that table does,
// and so does it when no table has a shape, as subscribers beside their sessions and complaints.
func (s *Server) storyMember(_ context.Context, f home.Family) (cube.Plan, bool, error) {
	members := slices.Clone(f.Members)
	slices.SortStableFunc(members, func(a, b home.Member) int { return cmp.Compare(b.Rows, a.Rows) })
	var tables []business.Table
	for _, m := range members {
		if t := f.Table(m.Dataset); t.Dataset != "" && t.Version == m.Version {
			tables = append(tables, t)
		}
	}
	for _, t := range tables {
		p, ok := cube.BuildPlan(t)
		if !ok {
			continue
		}
		if l, ok := labelPlan(tables); ok && p.Shape == cube.ShapeLog {
			return l, true, nil
		}
		if m, ok := cube.LongestMeasure(tables); ok && p.Shape == cube.ShapeMeasure {
			p = m
		}
		linkTime(f, &p)
		return p, true, nil
	}
	if l, ok := labelPlan(tables); ok {
		l.Noun = f.Nouns[l.Dataset]
		return l, true, nil
	}
	return cube.Plan{}, false, nil
}

// linkTime makes a shop's order lines count on their order's purchase date, through the order key both tables hold,
// and names the plan's rows by the table's noun.
func linkTime(f home.Family, p *cube.Plan) {
	p.Noun = f.Nouns[p.Dataset]
	s := f.Shop
	if s.Lines != p.Dataset || s.Orders == "" || s.Orders == s.Lines || s.OrderKey == "" || s.OrderedAt == "" || p.Time == s.OrderedAt {
		return
	}
	lines, orders := f.Table(p.Dataset), f.Table(s.Orders)
	if _, ok := lines.Column(s.OrderKey); !ok {
		return
	}
	if _, ok := orders.Column(s.OrderedAt); !ok || orders.Version == 0 {
		return
	}
	p.TimeFrom = &cube.TimeLink{Dataset: s.Orders, Version: orders.Version, Key: s.OrderKey, Column: s.OrderedAt}
	p.TimeKind = cube.TimeCalendar
}

// checkAsk is who the plan's rows can reach: an order line reaches its order's buyer when the order key links them.
func checkAsk(f home.Family, p cube.Plan) cube.AskCheck {
	ask := cube.CheckAsk(f.Table(p.Dataset), p.Shape)
	if ask.Mode != cube.AskNone || p.TimeFrom == nil || f.Shop.Buyer == "" {
		return ask
	}
	return cube.CheckAsk(f.Table(p.TimeFrom.Dataset), p.Shape)
}

// feedOf is whether the plan's data still gets rows, read from the table its time comes from. Data that stopped
// stopped on the family's last day, the end the brief names: subscribers who signed up until January 2025 and left
// until December 2025 stopped in December 2025.
func feedOf(f home.Family, p cube.Plan, now time.Time) cube.Feed {
	feed := cube.ReadFeed(f.Table(p.Dataset), p, now)
	if l := p.TimeFrom; l != nil {
		q := p
		q.Time = l.Column
		feed = cube.ReadFeed(f.Table(l.Dataset), q, now)
	}
	if feed.Live || feed.End.IsZero() {
		return feed
	}
	for _, m := range f.Members {
		if _, to, ok := home.DataSpan(m); ok {
			if end, err := time.Parse(time.DateOnly, to); err == nil && end.After(feed.End) {
				feed.End = end
			}
		}
	}
	feed.Live = !feed.End.Before(now.AddDate(0, 0, -cube.FeedDays))
	return feed
}

func labelPlan(tables []business.Table) (cube.Plan, bool) {
	for _, t := range tables {
		if p, ok := cube.LabelPlan(t); ok {
			return p, true
		}
	}
	return cube.Plan{}, false
}

func (s *Server) PostDatasetCube(ctx context.Context, req gen.PostDatasetCubeRequestObject) (gen.PostDatasetCubeResponseObject, error) {
	f, _, err := s.loadFamily(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	p, ok, err := s.storyMember(ctx, f)
	if err != nil {
		return nil, err
	}
	if !ok {
		return gen.PostDatasetCube409JSONResponse{ConflictJSONResponse: gen.ConflictJSONResponse{Code: "no_shape", Message: noShape}}, nil
	}
	if !s.hasCubeJob() {
		return gen.PostDatasetCube409JSONResponse{ConflictJSONResponse: gen.ConflictJSONResponse{Code: "no_cube_job", Message: "this stage has no cube job"}}, nil
	}
	st, found, err := cube.ReadState(ctx, s.deps.Home.Blobs, p.Dataset, p.Version)
	if err != nil {
		return nil, err
	}
	if found && st.Running(s.deps.Now()) {
		return gen.PostDatasetCube409JSONResponse{ConflictJSONResponse: gen.ConflictJSONResponse{Code: "cube_building", Message: "the cube of this version is being built"}}, nil
	}
	workers, minutes, err := s.startCube(withTrigger(ctx, timeline.TriggerPerson), p)
	if err != nil {
		return nil, err
	}
	return gen.PostDatasetCube202JSONResponse{Dataset: p.Dataset, Version: p.Version, Status: cube.StatusBuilding, Workers: &workers, Minutes: &minutes}, nil
}

func (s *Server) hasCubeJob() bool {
	return s.deps.Home.Cubes != nil && s.deps.Home.CubeJob != "" && s.deps.Home.Blobs != nil
}

// startCube marks the version's cube as building and starts its sized job.
func (s *Server) startCube(ctx context.Context, p cube.Plan) (workers, minutes int, err error) {
	workers, minutes = s.deps.Home.CubeSizing.Size(p.Rows)
	if err := cube.MarkBuilding(ctx, s.deps.Home.Blobs, p.Dataset, p.Version, s.deps.Now()); err != nil {
		return 0, 0, err
	}
	s.beginStep(ctx, []memberVersion{{p.Dataset, p.Version}}, timeline.StepCube, triggerOf(ctx))
	return workers, minutes, s.deps.Home.Cubes.StartCube(ctx, s.deps.Home.CubeJob, p, workers, minutes)
}

func storyKey(id string, version int) (pk, sk string) {
	return storyPrefix + id, fmt.Sprintf("VERSION#%06d", version)
}

// readStory reads the story the cube of this version told, built from the cube state it names; ok is false when
// the cube was built again since.
func (s *Server) readStory(ctx context.Context, p cube.Plan, st cube.State) (cube.Story, bool, error) {
	pk, sk := storyKey(p.Dataset, p.Version)
	body, ok, err := s.deps.Home.Blobs.GetBlob(ctx, pk, sk)
	if err != nil || !ok {
		return cube.Story{}, false, err
	}
	var out cube.Story
	if err := json.Unmarshal(body, &out); err != nil {
		return cube.Story{}, false, fmt.Errorf("decode the story of %s: %w", p.Dataset, err)
	}
	return out, out.CubeAt == st.At && out.Format == cube.StoryFormat, nil
}

// tellStory reads the story of a built cube, telling it again when the cube changed or the zone lookup loaded since, and keeps it.
func (s *Server) tellStory(ctx context.Context, f home.Family, p cube.Plan, st cube.State) (cube.Story, error) {
	enriched, err := s.familyEnriched(ctx, f)
	if err != nil {
		return cube.Story{}, err
	}
	zones := cube.ZonesReady(enriched) && p.Place != ""
	if old, ok, err := s.readStory(ctx, p, st); err != nil || (ok && old.Named == zones) {
		return old, err
	}
	names, err := cube.ReadPlaceNames(ctx, s.deps.Readouts.Queries, p, enriched)
	if err != nil {
		slog.WarnContext(ctx, "read the zone names failed, the story names places by id", "dataset", p.Dataset, "error", err)
	}
	p.Year = cube.NamedYear(cmp.Or(f.Name, f.ID))
	story, err := cube.Tell(ctx, s.deps.Readouts.Queries, p, st, names)
	story.Named = zones
	if err != nil {
		return cube.Story{}, err
	}
	cube.AddExamples(ctx, s.deps.Readouts.Queries, p, visibleColumns(f, p.Dataset), story.Rules)
	body, err := json.Marshal(story)
	if err != nil {
		return cube.Story{}, fmt.Errorf("encode the story of %s: %w", p.Dataset, err)
	}
	pk, sk := storyKey(p.Dataset, p.Version)
	if err := s.deps.Home.Blobs.PutBlob(ctx, pk, sk, body, s.deps.Now()); err != nil {
		slog.WarnContext(ctx, "keep the story failed", "dataset", p.Dataset, "error", err)
	}
	return story, nil
}

// visibleColumns are the columns of a member its readers may see in an example row: no masked or personal column.
func visibleColumns(f home.Family, id string) []string {
	t := f.Table(id)
	var out []string
	for i := range t.Columns {
		c := t.Columns[i]
		personal := t.Notes != nil && (slices.Contains(t.Notes.PII, c.Name) || t.Notes.Personal[c.Name] != "")
		if !c.Masked && !personal && !strings.HasPrefix(c.Name, "_") {
			out = append(out, c.Name)
		}
	}
	return out
}

// familyStory is the story of the family: from its story member's cube when built, else the cube state and why.
func (s *Server) familyStory(ctx context.Context, f home.Family) (gen.FamilyStory, *cube.Story, error) {
	out := gen.FamilyStory{Id: f.ID, Status: "none", Statements: []gen.StoryStatement{}, Rules: []gen.CleanRule{}, Starts: []gen.FieldStart{}}
	p, ok, err := s.storyMember(ctx, f)
	if err != nil || !ok {
		reason := noShape
		out.Reason = &reason
		return out, nil, err
	}
	out.Dataset, out.Version, out.Shape = &p.Dataset, &p.Version, &p.Shape
	line := cube.ShapeLine(p, f.Noun(p.Dataset))
	out.ShapeLine = &line
	if s.deps.Home.Blobs == nil {
		return out, nil, nil
	}
	st, found, err := cube.ReadState(ctx, s.deps.Home.Blobs, p.Dataset, p.Version)
	if err != nil || !found {
		reason := "the cube step has not run on this version"
		out.Reason = &reason
		return out, nil, err
	}
	out.Status = st.Status
	if st.Status != cube.StatusBuilt {
		reason := st.Reason
		if reason == "" && st.Status == cube.StatusBuilding {
			reason = "the cube is being built"
		}
		out.Reason = &reason
		return out, nil, nil
	}
	story, err := s.tellStory(ctx, f, p, st)
	if err != nil {
		return out, nil, err
	}
	return convertStory(out, story), &story, nil
}

func (s *Server) GetFamilyStory(ctx context.Context, req gen.GetFamilyStoryRequestObject) (gen.GetFamilyStoryResponseObject, error) {
	f, _, err := s.loadFamily(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	out, _, err := s.familyStory(ctx, f)
	if err != nil {
		return nil, fmt.Errorf("story of %s: %w: %w", f.ID, dataset.ErrQueryFailed, err)
	}
	return gen.GetFamilyStory200JSONResponse(out), nil
}

func convertStory(out gen.FamilyStory, st cube.Story) gen.FamilyStory {
	out.Rows, out.CleanRows, out.BuiltAt = &st.Rows, &st.CleanRows, &st.CubeAt
	out.CleanDrop, out.Repeats = optional(st.CleanDrop), optional(st.Repeats)
	if len(st.CleanByYear) > 0 {
		pts := convertPoints(st.CleanByYear)
		out.CleanByYear = &pts
	}
	for i := range st.Statements {
		s := &st.Statements[i]
		gs := gen.StoryStatement{Id: s.ID, Text: s.Text, Value: s.Value, Unit: s.Unit, Denominator: s.Denominator, Sql: s.SQL, Cells: s.Cells}
		if s.Chart != "" {
			gs.Chart = &struct {
				Kind   string           `json:"kind"`
				Points []gen.StoryPoint `json:"points"`
			}{s.Chart, convertPoints(s.Points)}
		}
		out.Statements = append(out.Statements, gs)
	}
	for i := range st.Rules {
		r := &st.Rules[i]
		gr := gen.CleanRule{Name: r.Name, Kind: r.Kind, Sql: r.SQL, Count: r.Count, Share: r.Share, ExamplesNote: optional(r.ExamplesNote)}
		if len(r.Months) > 0 {
			gr.Months = &r.Months
		}
		if len(r.Examples) > 0 {
			gr.Examples = &r.Examples
		}
		out.Rules = append(out.Rules, gr)
	}
	for _, x := range st.Starts {
		out.Starts = append(out.Starts, gen.FieldStart{Dataset: x.Dataset, Column: x.Column, Kind: x.Kind, Text: x.Text, Month: optional(x.Month), Value: optional(x.Value), Rows: x.Rows})
	}
	return out
}

func convertPoints(points []cube.Point) []gen.StoryPoint {
	out := make([]gen.StoryPoint, 0, len(points))
	for _, p := range points {
		out = append(out, gen.StoryPoint{Label: p.Label, Value: p.Value})
	}
	return out
}

// explainedRows are the empty rows the stored story's field starts explain, so no data request asks for them.
func (s *Server) explainedRows(ctx context.Context, f home.Family) []home.Explained {
	if s.deps.Home.Blobs == nil {
		return nil
	}
	return append(s.storyExplained(ctx, f), s.expectedRows(ctx, f)...)
}

// keptStory is the kept, fresh story of the family's built cube, when there is one.
func (s *Server) keptStory(ctx context.Context, f home.Family) (cube.Story, bool) {
	p, ok, err := s.storyMember(ctx, f)
	if err != nil || !ok {
		return cube.Story{}, false
	}
	st, found, err := cube.ReadState(ctx, s.deps.Home.Blobs, p.Dataset, p.Version)
	if err != nil || !found || st.Status != cube.StatusBuilt {
		return cube.Story{}, false
	}
	story, fresh, err := s.readStory(ctx, p, st)
	return story, err == nil && fresh
}

func (s *Server) storyExplained(ctx context.Context, f home.Family) []home.Explained {
	story, ok := s.keptStory(ctx, f)
	if !ok {
		return nil
	}
	var out []home.Explained
	for _, x := range story.Starts {
		if x.Rows > 0 {
			out = append(out, home.Explained{Dataset: x.Dataset, Column: x.Column, Rows: x.Rows, Why: x.Text, PerValue: x.Value != "" && x.Kind == cube.StartNotRecorded})
		}
	}
	return out
}

// RunReader reads a finished Glue run's arguments and error message.
type RunReader interface {
	RunArgs(ctx context.Context, job, runID string) (args map[string]string, message string, err error)
}

// endCube records a cube run that ended without success as not built, with Glue's reason, when the job itself could
// not say so: a stopped run, a timeout or a crash leaves the state at building otherwise.
func (s *Server) endCube(ctx context.Context, e GlueEndedEvent) error {
	runs, ok := s.deps.Glue.(RunReader)
	if !ok || e.JobName != s.deps.Home.CubeJob || s.deps.Home.Blobs == nil {
		return nil
	}
	args, message, err := runs.RunArgs(ctx, e.JobName, e.JobRunID)
	if err != nil {
		return err
	}
	var p cube.Plan
	if err := json.Unmarshal([]byte(args["--plan"]), &p); err != nil || p.Dataset == "" {
		return nil
	}
	versions := []memberVersion{{p.Dataset, p.Version}}
	if e.State == "SUCCEEDED" {
		s.finishStep(ctx, versions, timeline.StepCube, "")
		return errors.Join(s.sendCubeReady(ctx, p, e.JobRunID), s.tellAfterCube(ctx, p.Dataset))
	}
	s.finishStep(ctx, versions, timeline.StepCube, strings.ToLower(e.State))
	st, found, err := cube.ReadState(ctx, s.deps.Home.Blobs, p.Dataset, p.Version)
	if err != nil || found && st.Status != cube.StatusBuilding {
		return err
	}
	reason := "the cube job ended " + strings.ToLower(e.State)
	if message != "" {
		reason += ": " + message
	}
	return cube.MarkFailed(ctx, s.deps.Home.Blobs, p.Dataset, p.Version, reason, s.deps.Now())
}

// tellAfterCube tells the family's story and every other member's own once a cube is built, so the first reader does
// not wait for it.
func (s *Server) tellAfterCube(ctx context.Context, id string) error {
	f, _, err := s.loadFamily(ctx, id)
	if err != nil {
		return nil
	}
	versions := familyVersions(f)
	s.beginStep(ctx, versions, timeline.StepStory, timeline.TriggerEvent)
	defer s.finishStep(ctx, versions, timeline.StepStory, "")
	_, _, err = s.familyStory(ctx, f)
	s.tellMemberStories(ctx, f)
	return err
}

// tellMemberStories tells the own story of every member but the story member whose own cube is built: the family's
// story reads one table, so a table beside it with other places, other rows or another span, such as every station
// of a year beside one station's century, says what its own rows hold. A story still told under the current rules is
// kept; one that cannot be told leaves the old one.
func (s *Server) tellMemberStories(ctx context.Context, f home.Family) {
	owns := s.ownStories(ctx, f)
	for i := range owns {
		if _, err := s.tellStory(ctx, f, owns[i].plan, owns[i].state); err != nil {
			slog.WarnContext(ctx, "telling a member's own story failed; its old story stays", "dataset", owns[i].plan.Dataset, "error", err)
		}
	}
}

type ownStory struct {
	plan  cube.Plan
	state cube.State
}

// ownStories are the members but the story member whose own cube is built, each with its plan and cube state.
func (s *Server) ownStories(ctx context.Context, f home.Family) []ownStory {
	if s.deps.Home.Blobs == nil {
		return nil
	}
	lead, hasLead, err := s.storyMember(ctx, f)
	if err != nil {
		return nil
	}
	var out []ownStory
	for _, m := range f.Members {
		p, ok := memberPlan(f, m)
		if !ok || hasLead && p.Dataset == lead.Dataset {
			continue
		}
		st, found, err := cube.ReadState(ctx, s.deps.Home.Blobs, p.Dataset, p.Version)
		if err == nil && found && st.Status == cube.StatusBuilt {
			out = append(out, ownStory{p, st})
		}
	}
	return out
}

// memberPlan is the cube plan a member's own cube was built on, as the load planned it.
func memberPlan(f home.Family, m home.Member) (cube.Plan, bool) {
	t := f.Table(m.Dataset)
	if t.Dataset == "" || t.Version != m.Version {
		return cube.Plan{}, false
	}
	p, ok := cube.BuildPlan(t)
	if !ok {
		return cube.Plan{}, false
	}
	linkTime(f, &p)
	return p, true
}
