package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/quannh0308/ceap/services/internal/act/chooser"
	"github.com/quannh0308/ceap/services/internal/act/executor/autofill"
	"github.com/quannh0308/ceap/services/internal/act/executor/enrich"
	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

type batchWriter interface {
	WriteIDBatches(ctx context.Context, runID, kind string, ids []string, size int) ([]chooser.Batch, error)
	WriteProposalBatches(ctx context.Context, runID, kind string, props []chooser.Proposal, size int) ([]chooser.Batch, error)
	WriteManifest(ctx context.Context, runID string, batches []chooser.Batch) error
}

var batchKinds = []string{autofill.Kind, enrich.Kind, "ask", "hold", "fix", "route", "hand_off"}

func writeBatches(ctx context.Context, deps arbitrateDeps, run store.Run, spec program.Spec, allowed map[string][]string) (int, error) {
	var all []chooser.Batch
	for _, kind := range batchKinds {
		got, err := writeKindBatches(ctx, deps, run, spec, kind, allowed[kind])
		if err != nil {
			return 0, err
		}
		all = append(all, got...)
	}
	if err := deps.batches.WriteManifest(ctx, run.RunID, all); err != nil {
		return 0, err
	}
	return len(all), nil
}

func writeKindBatches(ctx context.Context, deps arbitrateDeps, run store.Run, spec program.Spec, kind string, ids []string) ([]chooser.Batch, error) {
	if kind == "hand_off" {
		return deps.batches.WriteIDBatches(ctx, run.RunID, kind, ids, max(len(ids), 1))
	}
	if kind != autofill.Kind && kind != enrich.Kind {
		return deps.batches.WriteIDBatches(ctx, run.RunID, kind, ids, deps.batchSize)
	}
	if !hasAction(spec, kind) {
		return nil, nil
	}
	props, err := deps.files.ReadProposalFile(ctx, run.RunID, kind)
	if errors.Is(err, chooser.ErrProposalsMissing) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("batch fills of run %s: %w", run.RunID, err)
	}
	var fills []chooser.Proposal
	for i := range props {
		if props[i].Kind == kind {
			fills = append(fills, props[i])
		}
	}
	return deps.batches.WriteProposalBatches(ctx, run.RunID, kind, fills, deps.batchSize)
}
