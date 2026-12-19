package main

import (
	"context"
	"errors"

	"github.com/quannh0308/ceap/services/internal/act/executor/route"
	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

// LetterSummary is a letter run of a price test: the letter CEAP wrote for the owner to send. CEAP sends nothing.
type LetterSummary struct {
	RunID  string `json:"runId"`
	Kind   string `json:"kind"`
	Mode   string `json:"mode"`
	Letter string `json:"letter"`
	Sent   bool   `json:"sent"`
}

// executePriceTests runs a price test: a route test sends its plan through the program's pricing route, and a letter
// test only renders the letter.
func executePriceTests(ctx context.Context, deps executeDeps, in executeInput) (any, error) {
	run, err := readLiveRun(ctx, deps.runs, in.RunID)
	if err != nil {
		return nil, err
	}
	a, err := readProgramAction(ctx, deps.programs, run, program.KindPriceTest)
	if errors.Is(err, ErrNoExecutor) {
		return LetterSummary{RunID: run.RunID, Kind: program.KindPriceTest}, nil
	}
	if err != nil {
		return nil, err
	}
	if a.Mode == program.PriceTestRoute {
		return executeRoutes(ctx, deps, in)
	}
	letter, err := program.RenderLetter(a)
	if err != nil {
		return nil, err
	}
	return LetterSummary{RunID: run.RunID, Kind: program.KindPriceTest, Mode: a.Mode, Letter: letter}, nil
}

// placeAskRun is whether an ask run belongs to a program whose ask is by place and hour; the route executor delivers it.
func placeAskRun(ctx context.Context, deps executeDeps, in executeInput) (bool, error) {
	if in.Event != "" {
		return false, nil
	}
	run, err := readLiveRun(ctx, deps.runs, in.RunID)
	if err != nil {
		return false, err
	}
	a, err := readProgramAction(ctx, deps.programs, run, "ask")
	if errors.Is(err, ErrNoExecutor) {
		return false, nil
	}
	return program.IsPlaceAsk(a), err
}

// kindAsRoute lets the route executor deliver the actions of a kind that runs on it: it lists them as route actions
// and stores each move under the action's own kind.
type kindAsRoute struct {
	route.ActionStore
	kind string
}

func (k kindAsRoute) ListRunActions(ctx context.Context, runID string) ([]store.Action, error) {
	all, err := k.ActionStore.ListRunActions(ctx, runID)
	if err != nil {
		return nil, err
	}
	out := make([]store.Action, 0, len(all))
	for i := range all {
		if all[i].Kind == k.kind {
			a := all[i]
			a.Kind = route.Kind
			out = append(out, a)
		}
	}
	return out, nil
}

func (k kindAsRoute) MoveAction(ctx context.Context, a *store.Action, from string) (bool, error) {
	moved := *a
	moved.Kind = k.kind
	return k.ActionStore.MoveAction(ctx, &moved, from)
}
