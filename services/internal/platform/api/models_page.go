package api

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/prove/readout"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
	"github.com/quannh0308/ceap/services/internal/understand/findings"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

const (
	modelPagePrefix = "MODELPAGE#"
	// pageVersions is how many versions, newest first, the runs list and the older-version list cover.
	pageVersions = 10
	reasonCap    = 300
)

// modelRuns reads the run records of the shown version and the versions before it, newest version first.
func (s *Server) modelRuns(ctx context.Context, dataset string, version int) (map[int][]findings.Run, error) {
	lister, ok := s.deps.Home.Blobs.(findings.RunLister)
	out := map[int][]findings.Run{}
	if !ok {
		return out, nil
	}
	for v := version; v >= 1 && v > version-pageVersions; v-- {
		runs, err := findings.ReadRuns(ctx, lister, dataset, v)
		if err != nil {
			return nil, err
		}
		out[v] = runs
	}
	return out, nil
}

// readPage reads what the newest run found: from the page kept with the run, or with one bounded query that it then
// keeps, so a second read runs no query. A run with a hidden result runs no query, except the ideas count.
func (s *Server) readPage(ctx context.Context, f home.Family, p cube.Plan, finder string, r findings.Run) (findings.Page, error) {
	pk, sk := modelPagePrefix+p.Dataset, finder+"#"+r.RunID
	var kept *findings.Page
	if err := readBlobInto(ctx, s, pk, sk, &kept); err != nil || kept != nil {
		if kept == nil {
			return findings.Page{}, err
		}
		return *kept, nil
	}
	if s.deps.Readouts.Queries == nil || (!r.Passed() && finder != findings.Ideas) || r.State != "succeeded" {
		return findings.Page{Finder: finder, RunID: r.RunID, Found: []string{}}, nil
	}
	sqlText := findings.PageSQL(p.Dataset, p.Version, finder, r.RunID)
	rows, err := s.deps.Readouts.Queries.RunQuery(ctx, sqlText, nil)
	if err != nil {
		return findings.Page{}, fmt.Errorf("read the %s page of %s v%d: %w", finder, p.Dataset, p.Version, err)
	}
	names, err := s.zoneNames(ctx, f.ID)
	if err != nil {
		return findings.Page{}, err
	}
	label := ""
	if len(f.Labels) > 0 {
		label = strings.ReplaceAll(f.Labels[0].Column, "_", " ")
	}
	page := findings.BuildPage(finder, r, rows, names, label)
	page.SQL, page.BuiltAt = sqlText, s.deps.Now().UTC().Format(time.RFC3339)
	body, err := json.Marshal(page)
	if err != nil {
		return findings.Page{}, err
	}
	return page, s.deps.Home.Blobs.PutBlob(ctx, pk, sk, body, s.deps.Now())
}

func (s *Server) zoneNames(ctx context.Context, family string) (cube.ZoneNames, error) {
	enriched, err := cube.ReadEnriched(ctx, s.deps.Home.Blobs, family)
	if err != nil {
		return nil, err
	}
	names, _, err := cube.ReadZoneNames(ctx, s.deps.Readouts.Queries, enriched)
	return names, err
}

func (s *Server) GetModelPage(ctx context.Context, req gen.GetModelPageRequestObject) (gen.GetModelPageResponseObject, error) {
	f, _, err := s.loadFamily(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	finder := string(req.Finder)
	out := gen.ModelPage{Id: f.ID, Finder: req.Finder, Title: findings.Titles[finder], Runs: []gen.ModelRun{}, Found: &[]gen.ModelPageLine{}}
	p, ok, err := s.storyMember(ctx, f)
	if err != nil {
		return nil, err
	}
	if !ok || s.deps.Home.Blobs == nil {
		out.Hidden = optionalText("This data has no story member yet, so the models have not run.")
		return gen.GetModelPage200JSONResponse(out), nil
	}
	out.Version = &p.Version
	byVersion, err := s.modelRuns(ctx, p.Dataset, p.Version)
	if err != nil {
		return nil, err
	}
	for v := p.Version; v >= 1 && v > p.Version-pageVersions; v-- {
		for _, r := range findings.RunsOf(byVersion[v], finder) {
			out.Runs = append(out.Runs, convertModelRun(finder, r))
		}
	}
	shown := findings.RunsOf(byVersion[p.Version], finder)
	var newest *findings.Run
	if len(shown) > 0 {
		newest = &shown[0]
	}
	if newest != nil {
		out.Judge = convertJudge(newest.Judge)
		out.Check = optionalText(findings.CheckText(newest.Judge))
		if newest.State == "skipped" {
			out.Skip = optionalText(newest.Skip)
		}
		page, err := s.readPage(ctx, f, p, finder, *newest)
		if err != nil {
			return nil, err
		}
		found := make([]gen.ModelPageLine, 0, len(page.Found))
		for _, line := range page.Found {
			found = append(found, gen.ModelPageLine{Text: line})
		}
		out.Found, out.Sql = &found, optionalText(page.SQL)
		if page.Labels != nil {
			out.LabelShare = &struct {
				Flagged float64 `json:"flagged"`
				Overall float64 `json:"overall"`
			}{page.Labels.Flagged, page.Labels.Overall}
		}
	}
	if hidden := findings.Hidden(newest, p.Version); hidden != "" {
		out.Hidden = &hidden
	}
	older := s.olderVersions(ctx, p)
	out.Older = &older
	return gen.GetModelPage200JSONResponse(out), nil
}

// olderVersions are the READY versions before the shown one that a person can run the models for.
func (s *Server) olderVersions(ctx context.Context, p cube.Plan) []int {
	out := []int{}
	if s.deps.Datasets == nil {
		return out
	}
	for v := p.Version - 1; v >= 1 && v > p.Version-pageVersions; v-- {
		if d, err := s.deps.Datasets.GetDatasetVersion(ctx, p.Dataset, v); err == nil && d.Status == dataset.StatusReady {
			out = append(out, v)
		}
	}
	return out
}

func convertJudge(j *findings.Judge) *gen.FinderJudge {
	if j == nil {
		return nil
	}
	return &gen.FinderJudge{Name: j.Name, Value: j.Value, Bar: j.Bar, Passed: j.Passed}
}

func convertModelRun(finder string, r findings.Run) gen.ModelRun {
	out := gen.ModelRun{Finder: gen.FinderName(finder), Version: r.Version, RunId: optionalText(r.RunID), State: gen.ModelRunState(r.State), Judge: convertJudge(r.Judge)}
	if out.State != gen.ModelRunStateSucceeded && out.State != gen.ModelRunStateSkipped && out.State != gen.ModelRunStateFailed {
		out.State = gen.ModelRunStateRunning
	}
	if at, err := time.Parse(time.RFC3339, r.At); err == nil {
		out.EndedAt = &at
	}
	if reason := strings.TrimSpace(r.Skip); reason != "" {
		if len(reason) > reasonCap {
			reason = reason[:reasonCap] + "..."
		}
		out.Reason = &reason
	}
	return out
}

func (s *Server) GetHypotheses(ctx context.Context, req gen.GetHypothesesRequestObject) (gen.GetHypothesesResponseObject, error) {
	f, _, err := s.loadFamily(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	out := gen.Hypotheses{Id: f.ID, Items: []gen.Hypothesis{}}
	p, ok, err := s.storyMember(ctx, f)
	if err != nil || !ok || s.deps.Home.Blobs == nil || s.deps.Readouts.Queries == nil {
		return gen.GetHypotheses200JSONResponse(out), err
	}
	out.Version = &p.Version
	byVersion, err := s.modelRuns(ctx, p.Dataset, p.Version)
	if err != nil {
		return nil, err
	}
	runs := findings.RunsOf(byVersion[p.Version], findings.Ideas)
	if len(runs) == 0 || runs[0].State != "succeeded" {
		return gen.GetHypotheses200JSONResponse(out), nil
	}
	rows, err := s.deps.Readouts.Queries.RunQuery(ctx, hypothesesSQL(p.Dataset, p.Version, runs[0].RunID), nil)
	if err != nil {
		return nil, fmt.Errorf("read the ideas of %s v%d: %w", p.Dataset, p.Version, err)
	}
	out.Items, out.NovelHeld = convertHypotheses(rows)
	return gen.GetHypotheses200JSONResponse(out), nil
}

func hypothesesSQL(dataset string, version int, runID string) string {
	return fmt.Sprintf(`SELECT hypothesis_id, coalesce(claim, ''), coalesce(kind, ''), verdict, coalesce(text, ''), effect, min_effect, coalesce(reason, ''), coalesce(novel, false) FROM "ds_%s__hypotheses" WHERE _dataset_version = %d AND run_id = '%s' ORDER BY CASE verdict WHEN 'held' THEN 0 WHEN 'did_not_hold' THEN 1 WHEN 'repeat' THEN 2 ELSE 3 END, hypothesis_id LIMIT 12`,
		dataset, version, runID)
}

func convertHypotheses(rows []readout.Row) ([]gen.Hypothesis, int) {
	out, novel := []gen.Hypothesis{}, 0
	for _, r := range rows {
		if len(r) < 9 {
			continue
		}
		h := gen.Hypothesis{Id: r[0], Claim: r[1], Kind: gen.HypothesisKind(r[2]), Verdict: gen.HypothesisVerdict(r[3]), Text: optionalText(r[4]), Reason: optionalText(r[7])}
		if !h.Kind.Valid() {
			h.Kind = gen.HypothesisKindCurated
		}
		if v, ok := readNumber(r[5]); ok {
			h.Effect = &v
		}
		if v, ok := readNumber(r[6]); ok {
			h.MinEffect = &v
		}
		if h.Verdict == gen.Held && r[8] == "true" {
			novel++
		}
		if h.Verdict.Valid() {
			out = append(out, h)
		}
	}
	return out, novel
}

func readNumber(s string) (float64, bool) {
	var v float64
	if strings.TrimSpace(s) == "" {
		return 0, false
	}
	_, err := fmt.Sscan(s, &v)
	return v, err == nil
}

// StartModelRun runs the models for an older version on a person's request: it sends CubeReady when the version's
// cube is built, and else starts the cube, whose end sends CubeReady. The machine's cost check covers the run.
func (s *Server) StartModelRun(ctx context.Context, req gen.StartModelRunRequestObject) (gen.StartModelRunResponseObject, error) {
	f, _, err := s.loadFamily(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, &dataset.FieldError{Field: "version", Reason: "is required"}
	}
	p, ok, err := s.storyMember(ctx, f)
	if err != nil {
		return nil, err
	}
	if !ok || s.deps.Home.Blobs == nil || s.deps.Events == nil {
		return gen.StartModelRun409JSONResponse{ConflictJSONResponse: gen.ConflictJSONResponse{Code: "no_models", Message: "this data or stage cannot run the models"}}, nil
	}
	v := req.Body.Version
	if v >= p.Version {
		return nil, &dataset.FieldError{Field: "version", Reason: fmt.Sprintf("must be older than the shown version %d; the shown version runs on its own", p.Version)}
	}
	if d, err := s.deps.Datasets.GetDatasetVersion(ctx, p.Dataset, v); err != nil || d.Status != dataset.StatusReady {
		return nil, &dataset.FieldError{Field: "version", Reason: fmt.Sprintf("version %d of %s is not READY", v, p.Dataset)}
	}
	old := p
	old.Version = v
	out := gen.ModelRun{Finder: req.Finder, Version: v, State: gen.ModelRunStateStarting}
	st, found, err := cube.ReadState(ctx, s.deps.Home.Blobs, p.Dataset, v)
	if err != nil {
		return nil, err
	}
	switch {
	case found && st.Status == cube.StatusBuilt:
		if err := s.deps.Events.Publish(ctx, CubeReadyType, CubeReadyEvent{Dataset: p.Dataset, Version: v, Family: f.ID}); err != nil {
			return nil, err
		}
		out.Reason = optionalText(fmt.Sprintf("The models start on version %d now. Each finder passes the cost check first.", v))
	case found && st.Running(s.deps.Now()):
		return gen.StartModelRun409JSONResponse{ConflictJSONResponse: gen.ConflictJSONResponse{Code: "cube_building", Message: "the cube of this version is being built; the models start after it"}}, nil
	case !s.hasCubeJob():
		return gen.StartModelRun409JSONResponse{ConflictJSONResponse: gen.ConflictJSONResponse{Code: "no_cube_job", Message: "this stage has no cube job"}}, nil
	default:
		if _, _, err := s.startCube(ctx, old); err != nil {
			return nil, err
		}
		out.Reason = optionalText(fmt.Sprintf("Version %d has no cube yet. CEAP builds it first; the models start when it is built.", v))
	}
	now := s.deps.Now().UTC()
	out.StartedAt = &now
	return gen.StartModelRun202JSONResponse(out), nil
}
