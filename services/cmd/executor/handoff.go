package main

import (
	"context"

	"github.com/quannh0308/ceap/services/internal/act/executor/handoff"
	"github.com/quannh0308/ceap/services/internal/act/program"
)

func executeHandOffs(ctx context.Context, deps executeDeps, in executeInput) (handoff.Summary, error) {
	run, err := readLiveRun(ctx, deps.runs, in.RunID)
	if err != nil {
		return handoff.Summary{}, err
	}
	v, err := deps.programs.GetProgramVersion(ctx, run.ProgramID, run.ProgramVersion)
	if err != nil {
		return handoff.Summary{}, err
	}
	b, problems := program.ParseBundle([]byte(v.SpecYAML), []byte(v.GapsSQL))
	if len(problems) > 0 {
		return handoff.Summary{}, &program.ProblemsError{Problems: problems}
	}
	cfg := handoff.Config{ReceiptDays: program.ReceiptDays(b.Spec), Format: handoff.FormatJSONL}
	for i := range b.Spec.Actions {
		a := &b.Spec.Actions[i]
		if a.Kind == handoff.Kind {
			cfg.To, cfg.Suggested = a.To, a.Suggested
			if a.Format != "" {
				cfg.Format = a.Format
			}
		}
	}
	return handoff.ExecuteHandOff(ctx, deps.handoff, run, cfg)
}
