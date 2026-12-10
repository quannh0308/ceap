package chooser

import (
	"context"
	"errors"
	"fmt"

	"github.com/quannh0308/ceap/services/internal/program"
)

const (
	MaxEligibleGaps = 100_000
	KindNone        = "none"
	NoteNoExecutor  = "executor_missing"
)

var (
	ErrTooManyGaps    = errors.New("too_many_gaps")
	ErrEstimateFailed = errors.New("estimate_failed")
)

type RunRef struct {
	RunID, ProgramID, Mode, RunDay string
	DatasetID, SubjectColumn       string
	ProgramVersion, DatasetVersion int
}

type Gap struct {
	GapID, Subject, Field, Detail string
	Eligible                      bool
}

type Estimate struct {
	Applies             bool
	Confidence          float64
	Cost                float64
	Note, Value, Source string
}

type Estimator interface {
	EstimateGaps(ctx context.Context, run RunRef, a program.Action, gaps []Gap) (map[string]Estimate, error)
}

type Proposal struct {
	GapID, Subject, Field, Kind, Note, Value, Source string
	Confidence                                       *float64
}

func ProposeActions(ctx context.Context, run RunRef, spec program.Spec, gaps []Gap, est map[string]Estimator) ([]Proposal, error) {
	var open []Gap
	for _, g := range gaps {
		if g.Eligible {
			open = append(open, g)
		}
	}
	if len(open) > MaxEligibleGaps {
		return nil, fmt.Errorf("run %s has %d eligible gaps, more than %d: %w", run.RunID, len(open), MaxEligibleGaps, ErrTooManyGaps)
	}
	chosen := make(map[string]Proposal, len(open))
	for _, a := range spec.Actions {
		if len(open) == 0 {
			break
		}
		next, err := proposeAction(ctx, run, a, open, est[a.Kind], chosen)
		if err != nil {
			return nil, err
		}
		open = next
	}
	for _, g := range open {
		chosen[g.GapID] = Proposal{GapID: g.GapID, Subject: g.Subject, Field: g.Field, Kind: KindNone}
	}
	out := make([]Proposal, 0, len(chosen))
	for _, g := range gaps {
		if p, ok := chosen[g.GapID]; ok && g.Eligible {
			out = append(out, p)
		}
	}
	return out, nil
}

func proposeAction(ctx context.Context, run RunRef, a program.Action, open []Gap, e Estimator, chosen map[string]Proposal) ([]Gap, error) {
	estimates := map[string]Estimate{}
	if e != nil {
		got, err := e.EstimateGaps(ctx, run, a, open)
		if err != nil {
			return nil, fmt.Errorf("estimate %s for run %s: %w: %w", a.Kind, run.RunID, err, ErrEstimateFailed)
		}
		estimates = got
	}
	var rest []Gap
	for _, g := range open {
		est := Estimate{Applies: true, Note: NoteNoExecutor}
		if e != nil {
			est = estimates[g.GapID]
		}
		if !est.Applies {
			rest = append(rest, g)
			continue
		}
		p := Proposal{GapID: g.GapID, Subject: g.Subject, Field: g.Field, Kind: a.Kind, Note: est.Note, Value: est.Value, Source: est.Source}
		if e != nil {
			confidence := est.Confidence
			p.Confidence = &confidence
		}
		chosen[g.GapID] = p
	}
	return rest, nil
}
