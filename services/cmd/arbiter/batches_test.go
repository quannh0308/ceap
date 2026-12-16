package main

import (
	"context"
	"testing"

	"github.com/quannh0308/ceap/services/internal/act/chooser"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

type memBatches struct {
	ids         map[string][]string
	fills       []chooser.Proposal
	manifest    []chooser.Batch
	err         error
	manifestErr error
}

func (m *memBatches) WriteIDBatches(_ context.Context, runID, kind string, ids []string, size int) ([]chooser.Batch, error) {
	if m.err != nil {
		return nil, m.err
	}
	m.ids[kind] = append(m.ids[kind], ids...)
	var out []chooser.Batch
	for n, span := range chooser.SplitBatches(len(ids), size) {
		out = append(out, chooser.Batch{Kind: kind, Key: chooser.BatchKey(runID, kind, n), Size: span[1] - span[0]})
	}
	return out, nil
}

func (m *memBatches) WriteProposalBatches(_ context.Context, runID, kind string, props []chooser.Proposal, size int) ([]chooser.Batch, error) {
	m.fills = append(m.fills, props...)
	var out []chooser.Batch
	for n, span := range chooser.SplitBatches(len(props), size) {
		out = append(out, chooser.Batch{Kind: kind, Key: chooser.BatchKey(runID, kind, n), Size: span[1] - span[0]})
	}
	return out, m.err
}

func (m *memBatches) WriteManifest(_ context.Context, _ string, batches []chooser.Batch) error {
	m.manifest = batches
	return m.manifestErr
}

func TestArbitrateWritesTheAllowedAsksAsBatches(t *testing.T) {
	deps, budgets, _, _ := stubArbitrateDeps(t)
	mem := deps.batches.(*memBatches)
	if _, err := arbitrateRun(context.Background(), deps, chooseInput{RunID: runID, Mode: "live"}); err != nil {
		t.Fatal(err)
	}
	if len(mem.ids["ask"]) != 2 || len(mem.manifest) != 1 || mem.manifest[0].Size != 2 {
		t.Fatalf("batches %v, manifest %+v", mem.ids, mem.manifest)
	}
	for _, id := range mem.ids["ask"] {
		if budgets.stored[id].Status != store.StatusAllowed {
			t.Fatalf("batched %s is %s", id, budgets.stored[id].Status)
		}
	}
}

func TestArbitrateBatchesTheChosenFills(t *testing.T) {
	deps, _, _, _ := stubArbitrateDeps(t)
	spec := "program: catalog-fill\ndataset: online_retail\ngaps: gaps.sql\nsubject: stock_code\nactions:\n  - kind: auto_fill\n    method: lookup_same_key\n" +
		"holdout: 0.1\nsuccess: description_present_and_correct\n"
	deps.programs = specPrograms{spec: spec}
	deps.executors = stubExecutors{err: store.ErrExecutorNotConnected}
	deps.files = stubFiles{props: []chooser.Proposal{{GapID: "g1", Kind: "auto_fill"}, {GapID: "g2", Kind: "auto_fill"}, {GapID: "g3", Kind: "none"}}}
	deps.batchSize = 1
	mem := deps.batches.(*memBatches)
	out, err := arbitrateRun(context.Background(), deps, chooseInput{RunID: runID, Mode: "live"})
	if err != nil || out.Batches != 2 || len(mem.fills) != 2 {
		t.Fatalf("out %+v, fills %d, err %v", out, len(mem.fills), err)
	}
	deps.files = stubFiles{err: chooser.ErrProposalsMissing}
	if out, err := arbitrateRun(context.Background(), deps, chooseInput{RunID: runID, Mode: "live"}); err != nil || out.Batches != 0 {
		t.Fatalf("missing fills: out %+v, err %v", out, err)
	}
	deps.files = stubFiles{err: errBoom}
	if _, err := arbitrateRun(context.Background(), deps, chooseInput{RunID: runID, Mode: "live"}); err == nil {
		t.Fatal("a failed fill read must fail")
	}
}

func TestArbitrateBatchesTheChosenGroundedFills(t *testing.T) {
	deps, _, _, _ := stubArbitrateDeps(t)
	spec := "program: catalog-fill\ndataset: online_retail\ngaps: gaps.sql\nsubject: stock_code\nactions:\n  - kind: enrich\n    method: app:rag-enrich/grounded\n" +
		"holdout: 0.1\nsuccess: description_present_and_correct\n"
	deps.programs = specPrograms{spec: spec}
	deps.executors = stubExecutors{err: store.ErrExecutorNotConnected}
	deps.files = stubFiles{props: []chooser.Proposal{{GapID: "g1", Kind: "enrich"}, {GapID: "g2", Kind: "ask"}}}
	deps.batchSize = 5
	mem := deps.batches.(*memBatches)
	out, err := arbitrateRun(context.Background(), deps, chooseInput{RunID: runID, Mode: "live"})
	if err != nil || out.Batches != 1 || len(mem.fills) != 1 {
		t.Fatalf("out %+v, fills %d, err %v", out, len(mem.fills), err)
	}
}
