package candidate

import (
	"context"
	"fmt"

	"github.com/quannh0308/ceap/services/internal/act/chooser"
	"github.com/quannh0308/ceap/services/internal/act/program"
)

type Store interface {
	ReadBoard(ctx context.Context, program string) (Board, error)
	PutCandidate(ctx context.Context, c Candidate) error
	FreezeSet(ctx context.Context, program string, s EvalSet) (bool, error)
	SetChampion(ctx context.Context, program, kind, id, at string) error
}

func FromPreview(spec program.Spec, runDay string, p chooser.Preview) []Candidate {
	var out []Candidate
	spend := Spend{CapUSD: spec.Arbitration.Budget[program.SpendBudgetKey], DailyVolume: p.EligibleGaps}
	for i := range spec.Actions {
		a := &spec.Actions[i]
		checks, cost := maskedOf(a.Kind, p)
		if len(checks) == 0 {
			continue
		}
		m := checks[0]
		set := fmt.Sprintf("%s/%s/%s", spec.Program, runDay, m.Field)
		id := a.Kind + ":" + a.Method
		card := ScoreCounts(MetricExactMatch, set+"|"+id, m.Correct, m.Filled, m.Masked, cost)
		out = append(out, Candidate{Program: spec.Program, Kind: KindFillMethod, ID: id, EvalSet: set, Scorecard: card, Spend: spend})
	}
	return out
}

func maskedOf(kind string, p chooser.Preview) (checks []chooser.MaskedCheck, cost float64) {
	switch {
	case kind == "auto_fill" && p.Autofill != nil:
		return p.Autofill.Masked, 0
	case kind == "enrich" && p.Enrich != nil:
		return p.Enrich.Masked, p.Enrich.CostPerCallUSD
	}
	return nil, 0
}

func Record(ctx context.Context, s Store, cands []Candidate, at string) ([]Candidate, error) {
	if len(cands) == 0 {
		return nil, nil
	}
	board, err := s.ReadBoard(ctx, cands[0].Program)
	if err != nil {
		return nil, err
	}
	out := make([]Candidate, 0, len(cands))
	for i := range cands {
		c, err := recordOne(ctx, s, &board, cands[i], at)
		if err != nil {
			return out, err
		}
		out = append(out, c)
	}
	return out, nil
}

func recordOne(ctx context.Context, s Store, board *Board, c Candidate, at string) (Candidate, error) {
	set := EvalSet{ID: c.EvalSet, Rows: c.Scorecard.Rows, Truth: "masked values", FrozenAt: at}
	if _, err := s.FreezeSet(ctx, c.Program, set); err != nil {
		return c, err
	}
	c.ScoredAt = at
	champ := board.ChampionOf(c.Kind)
	switch {
	case champ == nil && c.Scorecard.Rows >= MinSetRows:
		c.Status, c.Reason = StatusChampion, "first fill method of the program, so it is the champion"
		if err := s.SetChampion(ctx, c.Program, c.Kind, c.ID, at); err != nil {
			return c, err
		}
		board.Champions[c.Kind] = c.ID
	case champ != nil && champ.ID == c.ID:
		c.Status, c.Reason = StatusChampion, "current champion, rescored"
	case keepLiveStatus(board, &c):
	case champ != nil:
		c.Status, c.Reason = GateOffline(c.Scorecard, &champ.Scorecard, c.Spend)
	default:
		c.Status, c.Reason = GateOffline(c.Scorecard, nil, c.Spend)
	}
	board.Candidates = append(board.Candidates, c)
	return c, s.PutCandidate(ctx, c)
}
