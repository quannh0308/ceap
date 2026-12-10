package main

import (
	"context"

	"github.com/quannh0308/ceap/services/internal/arbiter"
	"github.com/quannh0308/ceap/services/internal/program"
	"github.com/quannh0308/ceap/services/internal/store"
)

func arbitrateHolds(ctx context.Context, deps arbitrateDeps, run store.Run, spec program.Spec, out arbitrateOutput) (arbitrateOutput, error) {
	if !hasHoldAction(spec) {
		return out, nil
	}
	props, err := deps.files.ReadProposalFile(ctx, run.RunID, arbiter.KindHold)
	if err != nil {
		return out, err
	}
	var pending []arbiter.Pending
	for i := range props {
		p := &props[i]
		if p.Kind != arbiter.KindHold || p.Choice == nil {
			continue
		}
		pending = append(pending, arbiter.Pending{Action: buildAction(run, p, ""), Spec: spec, Priority: spec.Arbitration.Priority})
	}
	decisions, err := arbiter.ArbitrateBatch(ctx, deps.budgets, arbiter.UTCDay(deps.now()), pending)
	if err != nil {
		return out, err
	}
	for _, d := range decisions {
		if d.Status == store.StatusDeferred {
			out.Deferred++
		} else {
			out.Allowed++
		}
	}
	return out, nil
}

func hasHoldAction(spec program.Spec) bool {
	for i := range spec.Actions {
		if spec.Actions[i].Kind == arbiter.KindHold {
			return true
		}
	}
	return false
}
