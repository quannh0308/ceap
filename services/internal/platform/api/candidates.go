package api

import (
	"context"
	"fmt"

	"github.com/quannh0308/ceap/services/internal/models/candidate"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
)

type CandidateReader interface {
	ReadBoard(ctx context.Context, program string) (candidate.Board, error)
}

func (s *Server) readBoard(ctx context.Context, id string) (candidate.Board, error) {
	if _, err := s.deps.Programs.GetLatestProgram(ctx, id); err != nil {
		return candidate.Board{}, err
	}
	if s.deps.Candidates == nil {
		return candidate.Board{Champions: map[string]string{}}, nil
	}
	return s.deps.Candidates.ReadBoard(ctx, id)
}

func (s *Server) ListProgramCandidates(ctx context.Context, req gen.ListProgramCandidatesRequestObject) (gen.ListProgramCandidatesResponseObject, error) {
	b, err := s.readBoard(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	out := gen.CandidateBoard{Program: req.Id, Candidates: []gen.Candidate{}, Champions: b.Champions, Sets: []gen.EvalSet{}}
	for i := range b.Candidates {
		out.Candidates = append(out.Candidates, convertCandidate(&b.Candidates[i]))
	}
	for _, set := range b.Sets {
		out.Sets = append(out.Sets, gen.EvalSet{Id: set.ID, Rows: set.Rows, Truth: set.Truth, FrozenAt: set.FrozenAt})
	}
	out.Drift = convertDrift(b.Drift)
	return gen.ListProgramCandidates200JSONResponse(out), nil
}

func (s *Server) ExplainCandidate(ctx context.Context, req gen.ExplainCandidateRequestObject) (gen.ExplainCandidateResponseObject, error) {
	b, err := s.readBoard(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	c, err := b.Find(req.Params.Candidate)
	if err != nil {
		return nil, fmt.Errorf("candidate %s of %s: %w", req.Params.Candidate, req.Id, err)
	}
	out := gen.CandidateExplanation{Candidate: convertCandidate(&c), Explanation: ExplainCandidate(&c, b.ChampionOf(c.Kind))}
	if champ := b.ChampionOf(c.Kind); champ != nil {
		g := convertCandidate(champ)
		out.Champion = &g
	}
	return gen.ExplainCandidate200JSONResponse(out), nil
}

func ExplainCandidate(c, champ *candidate.Candidate) string {
	card := c.Scorecard
	text := fmt.Sprintf("%s scored %.1f%% %s on %d frozen rows of %s (95%% interval %.1f%% to %.1f%%), at $%.5f per action.",
		c.ID, card.Value*100, card.Metric, card.Rows, c.EvalSet, card.CI95[0]*100, card.CI95[1]*100, card.CostPerAction)
	if champ == nil || champ.ID == c.ID {
		return text + " It is " + statusWords(c.Status) + ": " + c.Reason + "."
	}
	return fmt.Sprintf("%s The champion %s scored %.1f%%. It is %s: %s.", text, champ.ID, champ.Scorecard.Value*100, statusWords(c.Status), c.Reason)
}

func statusWords(status string) string {
	words := map[string]string{
		candidate.StatusScored: "scored but not yet judged", candidate.StatusOfflinePassed: "ready for a live check",
		candidate.StatusOfflineFailed: "not good enough offline", candidate.StatusLive: "in a live check",
		candidate.StatusChampion: "the champion", candidate.StatusRejected: "rejected",
	}
	if w, ok := words[status]; ok {
		return w
	}
	return status
}

func convertCandidate(c *candidate.Candidate) gen.Candidate {
	card := c.Scorecard
	out := gen.Candidate{
		Program: c.Program, Kind: gen.CandidateKind(c.Kind), Id: c.ID, Status: gen.CandidateStatus(c.Status), Reason: c.Reason,
		EvalSet: c.EvalSet, ScoredAt: c.ScoredAt,
		Scorecard: gen.Scorecard{
			Metric: card.Metric, Value: card.Value, Ci95: card.CI95[:], Rows: card.Rows, Failed: card.Failed,
			Coverage: card.Coverage, CostPerAction: card.CostPerAction, P95Ms: card.P95Ms, Auc: card.AUC,
		},
	}
	if c.LiveArm != "" {
		out.LiveArm = &c.LiveArm
	}
	return out
}

func convertDrift(d *candidate.Drift) *gen.Drift {
	if d == nil {
		return nil
	}
	out := &gen.Drift{Week: d.Week, Limit: d.Limit, Features: []gen.FeatureDrift{}}
	for _, f := range d.Features {
		out.Features = append(out.Features, gen.FeatureDrift{Feature: f.Feature, Psi: f.PSI, Drifted: f.Drifted})
	}
	return out
}
