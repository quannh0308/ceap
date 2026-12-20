package api

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/models/brain"
	"github.com/quannh0308/ceap/services/internal/models/candidate"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/store"
	"github.com/quannh0308/ceap/services/internal/prove/readout"
)

const (
	readoutRetrySeconds = 10
	readoutRunLimit     = 100
)

type ExtrasSource interface {
	ReadExtras(ctx context.Context, programID string, version int) (readout.Extras, error)
}

type ReadoutDeps struct {
	Queries readout.QueryRunner
	Extras  ExtrasSource
	Stamps  TableStamper
}

func (s *Server) GetProgramReadout(ctx context.Context, req gen.GetProgramReadoutRequestObject) (gen.GetProgramReadoutResponseObject, error) {
	v, err := s.deps.Programs.GetLatestProgram(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	b, problems := program.ParseBundle([]byte(v.SpecYAML), []byte(v.GapsSQL))
	if len(problems) > 0 {
		return nil, &program.ProblemsError{Problems: problems}
	}
	w, err := resolveReadoutWindow(req.Params, s.deps.Now())
	if err != nil {
		return nil, err
	}
	x, err := s.deps.Readouts.Extras.ReadExtras(ctx, req.Id, v.Version)
	if err != nil {
		return nil, err
	}
	if x.Champion, err = s.readChampion(ctx, b.Spec); err != nil {
		return nil, err
	}
	key := s.keyReadout(ctx, readoutInputs{Program: req.Id, Version: v.Version, Window: w, Extras: x})
	if out, ok := s.readCachedReadout(ctx, req.Id, w, key); ok {
		return gen.GetProgramReadout200JSONResponse(out), nil
	}
	r, err := readout.BuildReadout(ctx, s.deps.Readouts.Queries, b.Spec, w, x)
	if errors.Is(err, readout.ErrPending) {
		body := gen.Error{Code: "readout_pending", Message: "the readout query is still running", Details: []any{}}
		return gen.GetProgramReadout503JSONResponse{Body: body, Headers: gen.GetProgramReadout503ResponseHeaders{RetryAfter: readoutRetrySeconds}}, nil
	}
	if err != nil {
		return nil, err
	}
	out, err := s.finishReadout(ctx, req.Id, w, key, r)
	if err != nil {
		return nil, err
	}
	return gen.GetProgramReadout200JSONResponse(out), nil
}

func (s *Server) finishReadout(ctx context.Context, programID string, w readout.Window, key string, r readout.Readout) (gen.Readout, error) {
	if err := s.recordCampaignOutcome(ctx, programID, r); err != nil {
		return gen.Readout{}, err
	}
	out := convertReadout(r)
	var err error
	if out.Live, err = s.applyLiveCheck(ctx, programID, r); err != nil {
		return gen.Readout{}, err
	}
	out.OverRateLimit, err = s.findOverRateLimit(ctx, programID, w)
	if err == nil {
		err = s.pinReadout(ctx, programID, &out)
	}
	if err == nil {
		err = s.writeCachedReadout(ctx, programID, w, key, out)
	}
	return out, err
}

func (s *Server) findOverRateLimit(ctx context.Context, programID string, w readout.Window) (*int, error) {
	n, err := s.countOverRateLimit(ctx, programID, w)
	if err != nil || n == 0 {
		return nil, err
	}
	return &n, nil
}

func (s *Server) countOverRateLimit(ctx context.Context, programID string, w readout.Window) (int, error) {
	if s.deps.Catalog == nil || s.deps.Counts == nil {
		return 0, nil
	}
	runs, err := s.deps.Catalog.ListProgramRuns(ctx, programID, readoutRunLimit)
	if err != nil {
		return 0, err
	}
	total := 0
	for i := range runs {
		r := &runs[i]
		if r.Mode != store.ModeLive || r.RunDay < w.From || r.RunDay > w.To {
			continue
		}
		c, err := s.deps.Counts.CountRunActions(ctx, r.RunID)
		if err != nil {
			return 0, err
		}
		total += c.RateLimited
	}
	return total, nil
}

func (s *Server) readChampion(ctx context.Context, spec program.Spec) (*readout.Champion, error) {
	if spec.Rank == nil || s.deps.Models.Registry == nil {
		return nil, nil
	}
	v, found, err := s.deps.Models.Registry.GetChampion(ctx, spec.Rank.Model)
	if err != nil || !found {
		return nil, err
	}
	return &readout.Champion{Version: v.Version, OfflineGainAtBudget: v.Metrics.GainAtBudget}, nil
}

func (s *Server) applyLiveCheck(ctx context.Context, programID string, r readout.Readout) (*gen.LiveCheck, error) {
	st, ok := s.deps.Candidates.(candidate.Store)
	trial, ran := r.Arms["challenger"]
	if !ok || !ran {
		return nil, nil
	}
	board, err := st.ReadBoard(ctx, programID)
	if err != nil {
		return nil, err
	}
	arm := func(a readout.ArmStats) candidate.ArmResult {
		return candidate.ArmResult{Outcomes: a.Outcomes, Successes: a.Successes}
	}
	arms := [3]candidate.ArmResult{arm(r.Arms["treated"]), arm(trial), arm(r.Arms["holdout"])}
	v, err := candidate.ApplyLive(ctx, st, board, candidate.KindFillMethod, arms, s.deps.Now().UTC().Format(time.RFC3339))
	if err != nil || v.Decision == "" {
		return nil, err
	}
	return &gen.LiveCheck{Challenger: v.Challenger, Decision: gen.LiveCheckDecision(v.Decision), Reason: v.Reason}, nil
}

func (s *Server) recordCampaignOutcome(ctx context.Context, programID string, r readout.Readout) error {
	action := brain.FindCampaign(programID)
	treated, holdout := r.Arms["treated"], r.Arms["holdout"]
	if action == "" || s.deps.Home.Blobs == nil || treated.Outcomes+holdout.Outcomes == 0 {
		return nil
	}
	run := fmt.Sprintf("v%d-%s", r.Window.Version, r.Window.To)
	o := brain.CampaignOutcome{Action: action, Program: programID, Run: run, Treated: treated.Outcomes, Holdout: holdout.Outcomes,
		TreatedAnswers: treated.Successes, HoldoutAnswers: holdout.Successes}
	return brain.RecordOutcome(ctx, s.deps.Home.Blobs, o, s.deps.Now())
}
