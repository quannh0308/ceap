package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
	"github.com/quannh0308/ceap/services/internal/understand/findings"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

const replayPrefix = "REPLAY#"

// PeakReplayDeps start a replay forecast and send a replay plan to the stage's test topic, never to a person.
type PeakReplayDeps struct {
	Jobs  ReplayJobs
	Topic PlanTopic
}

// ReplayJobs starts the forecast job on the data up to an origin day.
type ReplayJobs interface {
	StartReplay(ctx context.Context, dataset string, version int, runID, origin string) error
}

// PlanTopic publishes a replay plan to the stage's test topic and names the topic.
type PlanTopic interface {
	PublishPlan(ctx context.Context, body string) (messageID string, err error)
	Name() string
}

func replayKey(family string, version int) (pk, sk string) {
	return replayPrefix + family, fmt.Sprintf("VERSION#%06d", version)
}

func (s *Server) GetPeakReplay(ctx context.Context, req gen.GetPeakReplayRequestObject) (gen.GetPeakReplayResponseObject, error) {
	f, _, err := s.loadFamily(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	p, ok, err := s.storyMember(ctx, f)
	if err != nil || !ok || s.deps.Home.Blobs == nil {
		return gen.GetPeakReplay200JSONResponse(convertReplay(cube.PeakReplay{State: cube.ReplayNone, Label: cube.ReplayLabel})), err
	}
	r, err := s.readReplay(ctx, f.ID, p.Version)
	if err != nil {
		return nil, err
	}
	if r.State == cube.ReplayForecasting {
		if _, err := s.replayRun(ctx, p, &r); err != nil {
			return nil, err
		}
	}
	return gen.GetPeakReplay200JSONResponse(convertReplay(r)), nil
}

// StartPeakReplay starts the replay forecast from an origin day, or, once that forecast has run, builds the plan from
// it, sends it to the test topic and reads the days after the origin as what happened. A finished replay is kept.
func (s *Server) StartPeakReplay(ctx context.Context, req gen.StartPeakReplayRequestObject) (gen.StartPeakReplayResponseObject, error) {
	f, _, err := s.loadFamily(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, &dataset.FieldError{Field: "origin", Reason: "is required"}
	}
	origin := req.Body.Origin.Format(time.DateOnly)
	p, ok, err := s.storyMember(ctx, f)
	if err != nil {
		return nil, err
	}
	switch {
	case !ok || p.Shape != cube.ShapeTrip || p.Place == "":
		return replayConflict("not_trips", "a peak push replay needs trip data with places"), nil
	case s.deps.Home.Blobs == nil || s.deps.PeakReplay.Jobs == nil || s.deps.PeakReplay.Topic == nil || s.deps.FreeAsk.Athena.Client == nil:
		return replayConflict("no_replay", "this stage has no replay job, no test topic or no Athena"), nil
	}
	r, err := s.readReplay(ctx, f.ID, p.Version)
	if err != nil {
		return nil, err
	}
	if r, err = s.advanceReplay(ctx, f, p, r, origin); err != nil {
		return nil, err
	}
	return gen.StartPeakReplay202JSONResponse(convertReplay(r)), nil
}

// advanceReplay starts a replay with a new origin or after a failure, finishes one whose forecast has run, and keeps a
// finished one as it is.
func (s *Server) advanceReplay(ctx context.Context, f home.Family, p cube.Plan, r cube.PeakReplay, origin string) (cube.PeakReplay, error) {
	if r.Origin != origin || r.State == cube.ReplayFailed || r.State == cube.ReplayNone {
		return s.startReplay(ctx, p, origin)
	}
	if r.State != cube.ReplayForecasting {
		return r, nil
	}
	ran, err := s.replayRun(ctx, p, &r)
	if err != nil || !ran {
		return r, err
	}
	err = s.finishReplay(ctx, f, p, &r)
	return r, err
}

func replayConflict(code, message string) gen.StartPeakReplay409JSONResponse {
	return gen.StartPeakReplay409JSONResponse{ConflictJSONResponse: gen.ConflictJSONResponse{Code: code, Message: message}}
}

func (s *Server) readReplay(ctx context.Context, family string, version int) (cube.PeakReplay, error) {
	var out *cube.PeakReplay
	pk, sk := replayKey(family, version)
	if err := readBlobInto(ctx, s, pk, sk, &out); err != nil || out == nil {
		return cube.PeakReplay{State: cube.ReplayNone, Label: cube.ReplayLabel}, err
	}
	return *out, nil
}

func (s *Server) keepReplay(ctx context.Context, family string, version int, r cube.PeakReplay) error {
	body, err := json.Marshal(r)
	if err != nil {
		return fmt.Errorf("encode the replay of %s: %w", family, err)
	}
	pk, sk := replayKey(family, version)
	return s.deps.Home.Blobs.PutBlob(ctx, pk, sk, body, s.deps.Now())
}

func (s *Server) startReplay(ctx context.Context, p cube.Plan, origin string) (cube.PeakReplay, error) {
	now := s.deps.Now().UTC()
	r := cube.PeakReplay{State: cube.ReplayForecasting, Label: cube.ReplayLabel, Origin: origin, StartedAt: now.Format(time.RFC3339),
		RunID: "replay-" + strings.ReplaceAll(origin, "-", "") + "-" + now.Format("20060102t150405")}
	if err := s.deps.PeakReplay.Jobs.StartReplay(ctx, p.Dataset, p.Version, r.RunID, origin); err != nil {
		return cube.PeakReplay{}, err
	}
	return r, s.keepReplay(ctx, p.Dataset, p.Version, r)
}

// replayRun reads the run record of the replay forecast: ran is whether it succeeded; a failed or skipped run fails
// the replay with its reason.
func (s *Server) replayRun(ctx context.Context, p cube.Plan, r *cube.PeakReplay) (ran bool, err error) {
	lister, ok := s.deps.Home.Blobs.(findings.RunLister)
	if !ok {
		return false, nil
	}
	runs, err := findings.ReadRuns(ctx, lister, p.Dataset, p.Version)
	if err != nil {
		return false, err
	}
	for _, run := range runs {
		if run.Finder != cube.ReplayFinder || run.RunID != r.RunID {
			continue
		}
		if run.State == "succeeded" {
			return true, nil
		}
		r.State, r.Reason = cube.ReplayFailed, cmpOr(run.Skip, "the replay forecast did not run")
		return false, s.keepReplay(ctx, p.Dataset, p.Version, *r)
	}
	return false, nil
}

// finishReplay builds the plan from the replay forecast as the shown proposal is built, labelled a replay, sends it to
// the test topic and reads what happened.
func (s *Server) finishReplay(ctx context.Context, f home.Family, p cube.Plan, r *cube.PeakReplay) error {
	sqlText, err := cube.ReplayPeakSQL(p.Dataset, p.Version, r.RunID)
	if err != nil {
		return err
	}
	rows, err := s.athenaRows(ctx, sqlText)
	if err != nil {
		return err
	}
	points := cube.ReadForecast(rows)
	r.SQL = sqlText
	pp, err := s.replayPlan(ctx, f, p, points, sqlText)
	if errors.Is(err, cube.ErrNoPeaks) {
		r.State, r.Reason = cube.ReplayNoPeaks, err.Error()
		return s.keepReplay(ctx, p.Dataset, p.Version, *r)
	}
	if err != nil {
		return err
	}
	r.Plan, r.AfterSQL = pp, cube.AfterSQL(p, pp)
	after, err := s.athenaRows(ctx, r.AfterSQL)
	if err != nil {
		return err
	}
	cube.ReadReplay(r, points, cube.ReadAfter(after))
	if err := s.sendReplay(ctx, p, r); err != nil {
		return err
	}
	return s.keepReplay(ctx, p.Dataset, p.Version, *r)
}

func (s *Server) replayPlan(ctx context.Context, f home.Family, p cube.Plan, points []cube.ForecastPoint, sqlText string) (*cube.PeakPush, error) {
	qs, _, reason, err := s.familyAsked(ctx, f)
	if err != nil {
		return nil, err
	}
	if reason != "" || qs.Guidance == nil || len(qs.Guidance.Pairs) == 0 {
		return nil, cube.ErrNoPeaks
	}
	names := map[string]string{}
	for _, pr := range qs.Guidance.Pairs {
		names[pr.Treated], names[pr.Held] = pr.TreatedName, pr.HeldName
	}
	fee, err := s.peakFee(ctx, f.ID)
	if err != nil {
		return nil, err
	}
	return cube.ProposePeakPush(cube.PeakInput{Dataset: p.Dataset, Version: p.Version, Points: points, Pairs: qs.Guidance.Pairs, Fee: fee,
		Names: names, Replay: true, SQL: sqlText})
}

// replayMessage is what the test topic gets: the plan a route would get, marked a replay.
type replayMessage struct {
	Kind    string          `json:"kind"`
	Replay  bool            `json:"replay"`
	Label   string          `json:"label"`
	Dataset string          `json:"dataset"`
	Version int             `json:"version"`
	Origin  string          `json:"origin"`
	PlanID  string          `json:"planId"`
	Slots   []cube.PeakSlot `json:"slots"`
	Control []string        `json:"control"`
}

func (s *Server) sendReplay(ctx context.Context, p cube.Plan, r *cube.PeakReplay) error {
	body, err := json.Marshal(replayMessage{Kind: r.Plan.Kind, Replay: true, Label: cube.ReplayLabel, Dataset: p.Dataset, Version: p.Version, Origin: r.Origin,
		PlanID: r.Plan.PlanID, Slots: r.Plan.Slots, Control: r.Plan.Control})
	if err != nil {
		return fmt.Errorf("encode the replay plan: %w", err)
	}
	id, err := s.deps.PeakReplay.Topic.PublishPlan(ctx, string(body))
	if err != nil {
		return err
	}
	r.State, r.MessageID, r.Topic, r.SentAt = cube.ReplaySent, id, s.deps.PeakReplay.Topic.Name(), s.deps.Now().UTC().Format(time.RFC3339)
	return nil
}

func convertReplay(r cube.PeakReplay) gen.PeakReplay {
	body, _ := json.Marshal(r)
	if out := decodeAs[gen.PeakReplay](body); out != nil {
		return *out
	}
	return gen.PeakReplay{State: r.State, Label: r.Label}
}
