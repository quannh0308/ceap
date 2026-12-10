package main

import (
	"context"

	"github.com/quannh0308/ceap/services/internal/arbiter"
	"github.com/quannh0308/ceap/services/internal/program"
	"github.com/quannh0308/ceap/services/internal/store"
)

func arbitrateHolds(ctx context.Context, deps arbitrateDeps, run store.Run, spec program.Spec, out arbitrateOutput) (arbitrateOutput, error) {
	out, err := arbitrateBudgeted(ctx, deps, run, spec, out, arbiter.KindHold)
	if err != nil {
		return out, err
	}
	if out, err = arbitrateBudgeted(ctx, deps, run, spec, out, arbiter.KindFix); err != nil {
		return out, err
	}
	return arbitrateBudgeted(ctx, deps, run, spec, out, arbiter.KindRoute)
}

func arbitrateBudgeted(ctx context.Context, deps arbitrateDeps, run store.Run, spec program.Spec, out arbitrateOutput, kind string) (arbitrateOutput, error) {
	if !hasAction(spec, kind) {
		return out, nil
	}
	props, err := deps.files.ReadProposalFile(ctx, run.RunID, kind)
	if err != nil {
		return out, err
	}
	var pending []arbiter.Pending
	for i := range props {
		p := &props[i]
		if p.Kind != kind || p.Choice == nil {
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

func hasAction(spec program.Spec, kind string) bool {
	for i := range spec.Actions {
		if spec.Actions[i].Kind == kind {
			return true
		}
	}
	return false
}
