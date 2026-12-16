package fix

import (
	"context"

	"github.com/quannh0308/ceap/services/internal/act/chooser"
	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

const NoteAttemptsUsed = "attempts_used"

type LatestReader interface {
	LatestAttempt(ctx context.Context, program, subject string) (store.FixAttempt, bool, error)
}

type AttemptEstimator struct {
	Attempts LatestReader
}

func IsUsedUp(latest store.FixAttempt, found bool, maxAttempts int) bool {
	return found && NextAttempt(latest, found) > maxAttempts
}

func (e AttemptEstimator) EstimateGaps(ctx context.Context, run chooser.RunRef, a program.Action, gaps []chooser.Gap) (map[string]chooser.Estimate, error) {
	limit := program.MinFixAttempts
	if a.MaxAttempts != nil {
		limit = *a.MaxAttempts
	}
	out := make(map[string]chooser.Estimate, len(gaps))
	for _, g := range gaps {
		latest, found, err := e.Attempts.LatestAttempt(ctx, run.ProgramID, g.Subject)
		if err != nil {
			return nil, err
		}
		if IsUsedUp(latest, found, limit) {
			out[g.GapID] = chooser.Estimate{Note: NoteAttemptsUsed}
			continue
		}
		out[g.GapID] = chooser.Estimate{Applies: true, Confidence: program.ExpectedResponseOf(a)}
	}
	return out, nil
}
