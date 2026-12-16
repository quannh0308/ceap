package main

import (
	"context"

	"github.com/quannh0308/ceap/services/internal/act/arbiter"
	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

func arbitrateHolds(ctx context.Context, deps arbitrateDeps, run store.Run, spec program.Spec, out arbitrateOutput, allowed map[string][]string) (arbitrateOutput, error) {
	out, err := arbitrateBudgeted(ctx, deps, run, spec, out, arbiter.KindHold, allowed)
	if err != nil {
		return out, err
	}
	if out, err = arbitrateBudgeted(ctx, deps, run, spec, out, arbiter.KindFix, allowed); err != nil {
		return out, err
	}
	if out, err = arbitrateBudgeted(ctx, deps, run, spec, out, arbiter.KindRoute, allowed); err != nil {
		return out, err
	}
	return arbitrateBudgeted(ctx, deps, run, spec, out, arbiter.KindHandOff, allowed)
}

func arbitrateBudgeted(ctx context.Context, deps arbitrateDeps, run store.Run, spec program.Spec, out arbitrateOutput, kind string, allowed map[string][]string) (arbitrateOutput, error) {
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
	return tallyDecisions(out, decisions, kind, allowed), nil
}

func hasAction(spec program.Spec, kind string) bool {
	for i := range spec.Actions {
		if spec.Actions[i].Kind == kind {
			return true
		}
	}
	return false
}
