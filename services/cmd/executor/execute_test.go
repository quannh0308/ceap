package main

import (
	"context"
	"errors"
	"io/fs"
	"testing"
	"time"

	"github.com/quannh0308/ceap/apps"
	"github.com/quannh0308/ceap/services/internal/act/chooser"
	"github.com/quannh0308/ceap/services/internal/act/executor/ask"
	"github.com/quannh0308/ceap/services/internal/act/executor/autofill"
	"github.com/quannh0308/ceap/services/internal/act/executor/hold"
	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/act/result"
	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

const runID = "01JF3Q8M6Y4K2T9W0B5N7C1D2E"

type fakeRuns map[string]store.Run

func (f fakeRuns) GetRun(_ context.Context, id string) (store.Run, error) {
	r, ok := f[id]
	if !ok {
		return store.Run{}, store.ErrRunNotFound
	}
	return r, nil
}

type fakePrograms struct{ spec string }

func (f fakePrograms) PutProgramVersion(context.Context, program.Version) error { return nil }

func (f fakePrograms) GetLatestProgram(ctx context.Context, id string) (program.Version, error) {
	return f.GetProgramVersion(ctx, id, 1)
}

func (f fakePrograms) GetProgramVersion(_ context.Context, id string, version int) (program.Version, error) {
	if id != "catalog-fill" {
		return program.Version{}, program.ErrProgramNotFound
	}
	return program.Version{ID: id, Version: version, SpecYAML: f.spec, GapsSQL: "SELECT 1"}, nil
}

type fakeFiles struct {
	props   []chooser.Proposal
	batches map[string][]chooser.Proposal
	ids     map[string][]string
	err     error
}

func (f fakeFiles) ReadProposalFile(context.Context, string, string) ([]chooser.Proposal, error) {
	return f.props, f.err
}

func (f fakeFiles) ReadProposalBatch(_ context.Context, key string) ([]chooser.Proposal, error) {
	return f.batches[key], f.err
}

func (f fakeFiles) ReadIDBatch(_ context.Context, key string) ([]string, error) {
	return f.ids[key], f.err
}

type memWriter struct{ actions []store.Action }

func (m *memWriter) PutActions(_ context.Context, items []store.Action) (int, error) {
	m.actions = append(m.actions, items...)
	return len(items), nil
}

func (m *memWriter) PutResults(context.Context, []result.Row) error { return nil }

func (m *memWriter) PutActionRecords(context.Context, []chooser.ActionRecord) error { return nil }

func (m *memWriter) EmitBatch(context.Context, string, string, []string, store.Run) error { return nil }

func catalogSpec(t *testing.T) string {
	t.Helper()
	spec, err := fs.ReadFile(app.OpenTemplates(apps.Catalog), "catalog-fill/program.yaml")
	if err != nil {
		t.Fatal(err)
	}
	return string(spec)
}

func buildDeps(t *testing.T, props []chooser.Proposal) (executeDeps, *memWriter) {
	t.Helper()
	live := store.Run{RunID: runID, ProgramID: "catalog-fill", Mode: store.ModeLive, ProgramVersion: 3, ApprovedBy: "user-sub"}
	dry := store.Run{RunID: "DRY", ProgramID: "catalog-fill", Mode: store.ModeDryRun, ProgramVersion: 3}
	w := &memWriter{}
	return executeDeps{
		runs: fakeRuns{runID: live, "DRY": dry}, programs: fakePrograms{spec: catalogSpec(t)},
		files: fakeFiles{props: props}, writer: w, now: func() time.Time { return time.Unix(0, 0) },
		executors: fakeExecutors{err: store.ErrExecutorNotConnected},
	}, w
}

func confidence(v float64) *float64 { return &v }

type fakeExecutors struct {
	cfg store.ExecutorConfig
	err error
}

func (f fakeExecutors) GetExecutorConfig(context.Context, string, string) (store.ExecutorConfig, error) {
	return f.cfg, f.err
}

type noActions struct{ listed int }

func (n *noActions) ListRunActions(context.Context, string) ([]store.Action, error) {
	n.listed++
	return nil, nil
}

func (n *noActions) MoveAction(context.Context, *store.Action, string) (bool, error) {
	return false, nil
}

func TestExecuteAsksReadsTheConfig(t *testing.T) {
	deps, _ := buildDeps(t, nil)
	got, err := executeKind(context.Background(), deps, executeInput{RunID: runID, Kind: "ask"})
	if err != nil || got.(ask.Summary).Kind != "ask" {
		t.Fatalf("not connected: %+v, %v", got, err)
	}
	actions := &noActions{}
	deps.executors, deps.ask = fakeExecutors{}, ask.Deps{Actions: actions}
	if _, err := executeKind(context.Background(), deps, executeInput{RunID: runID, Kind: "ask"}); err != nil || actions.listed != 1 {
		t.Fatalf("connected: listed %d, err %v", actions.listed, err)
	}
	deps.executors = fakeExecutors{err: errors.New("boom")}
	if _, err := executeKind(context.Background(), deps, executeInput{RunID: runID, Kind: "ask"}); err == nil {
		t.Fatal("a failed config read must fail")
	}
	if _, err := executeKind(context.Background(), deps, executeInput{RunID: "DRY", Kind: "ask"}); err == nil {
		t.Fatal("a dry run must not send asks")
	}
}

func TestExecuteAutoFillUsesTheProgramThreshold(t *testing.T) {
	props := []chooser.Proposal{
		{GapID: "g1", Kind: "auto_fill", Value: "BOX", Confidence: confidence(0.95)},
		{GapID: "g2", Kind: "auto_fill", Value: "MUG", Confidence: confidence(0.85)},
	}
	deps, w := buildDeps(t, props)
	got, err := newHandler(deps)(context.Background(), executeInput{RunID: runID, Kind: "auto_fill"})
	if err != nil {
		t.Fatal(err)
	}
	summary := got.(autofill.FillSummary)
	if summary.Executed != 1 || summary.BelowThreshold != 1 || len(w.actions) != 1 || w.actions[0].GapID != "g1" {
		t.Fatalf("summary %+v, actions %+v", got, w.actions)
	}
}

func TestExecuteEnrichWritesTheChosenGroundedFills(t *testing.T) {
	props := []chooser.Proposal{
		{GapID: "g1", Kind: "enrich", Value: "WHITE HEART", Source: "grounded in 1 passages", Confidence: confidence(0.85)},
		{GapID: "g2", Kind: "enrich", Value: "MUG", Confidence: confidence(0.75)},
	}
	deps, w := buildDeps(t, props)
	deps.programs = fakePrograms{spec: "program: catalog-fill\ndataset: online_retail\ngaps: gaps.sql\nsubject: stock_code\nactions:\n  - kind: enrich\n    method: app:rag-enrich/grounded\nholdout: 0.1\nsuccess: description_present_and_correct\n"}
	got, err := newHandler(deps)(context.Background(), executeInput{RunID: runID, Kind: "enrich"})
	if err != nil {
		t.Fatal(err)
	}
	summary := got.(autofill.FillSummary)
	if summary.Kind != "enrich" || summary.Executed != 1 || len(w.actions) != 1 || w.actions[0].Kind != "enrich" || w.actions[0].Source == "" {
		t.Fatalf("summary %+v, actions %+v", got, w.actions)
	}
}

func TestExecuteErrors(t *testing.T) {
	cases := []struct {
		name string
		edit func(*executeDeps, *executeInput)
		want error
	}{
		{"kind without an executor", func(_ *executeDeps, in *executeInput) { in.Kind = "explain" }, ErrNoExecutor},
		{"unknown run", func(_ *executeDeps, in *executeInput) { in.RunID = "nope" }, store.ErrRunNotFound},
		{"dry run", func(_ *executeDeps, in *executeInput) { in.RunID = "DRY" }, nil},
		{"proposals missing", func(d *executeDeps, _ *executeInput) { d.files = fakeFiles{err: chooser.ErrProposalsMissing} }, chooser.ErrProposalsMissing},
		{"broken program", func(d *executeDeps, _ *executeInput) { d.programs = fakePrograms{spec: "program: [x"} }, program.ErrInvalidProgram},
	}
	for _, c := range cases {
		deps, _ := buildDeps(t, nil)
		in := executeInput{RunID: runID, Kind: "auto_fill"}
		c.edit(&deps, &in)
		_, err := executeKind(context.Background(), deps, in)
		if err == nil || (c.want != nil && !errors.Is(err, c.want)) {
			t.Errorf("%s: err = %v", c.name, err)
		}
	}
}

func TestReadMinConfidenceDefaultsWithoutAnAutoFillAction(t *testing.T) {
	spec := "program: catalog-fill\ndataset: online_retail\ngaps: gaps.sql\nsubject: stock_code\nactions:\n  - kind: ask\n    who: o\n    channel: email\nholdout: 0.1\nsuccess: answered\n"
	got, err := readMinConfidence(context.Background(), fakePrograms{spec: spec}, store.Run{ProgramID: "catalog-fill", ProgramVersion: 1}, "auto_fill")
	if err != nil || got != autofill.DefaultMinConfidence {
		t.Fatalf("got %v, %v", got, err)
	}
	if _, err := readMinConfidence(context.Background(), fakePrograms{}, store.Run{ProgramID: "other"}, "auto_fill"); !errors.Is(err, program.ErrProgramNotFound) {
		t.Fatalf("err = %v", err)
	}
}

type holdActions struct{ noActions }

func (h *holdActions) GetAction(context.Context, string, string) (store.Action, error) {
	return store.Action{}, nil
}

func TestExecuteHoldsListsTheRun(t *testing.T) {
	deps, _ := buildDeps(t, nil)
	actions := &holdActions{}
	deps.hold = hold.Deps{Actions: actions}
	got, err := executeKind(context.Background(), deps, executeInput{RunID: runID, Kind: "hold"})
	if err != nil || got.(hold.Summary).Kind != "hold" || actions.listed != 1 {
		t.Fatalf("got %+v, listed %d, err %v", got, actions.listed, err)
	}
	if _, err := executeKind(context.Background(), deps, executeInput{RunID: "DRY", Kind: "hold"}); err == nil {
		t.Fatal("a dry run must not hold")
	}
}

type timeoutActions map[string]store.Action

func (m timeoutActions) GetAction(_ context.Context, _, id string) (store.Action, error) {
	a, ok := m[id]
	if !ok {
		return store.Action{}, store.ErrActionNotFound
	}
	return a, nil
}

type storedResults struct{ got []store.Result }

func (s *storedResults) PutResult(_ context.Context, r store.Result) error {
	s.got = append(s.got, r)
	return nil
}

type dropSink struct{}

func (dropSink) SendRecords(context.Context, []any) error { return nil }

type dropEvents struct{}

func (dropEvents) Publish(context.Context, string, any) error { return nil }

func TestExecuteHoldTimeoutWritesATimeoutResult(t *testing.T) {
	deps, _ := buildDeps(t, nil)
	results := &storedResults{}
	deps.results = result.Deps{
		Actions: timeoutActions{"h1": {RunID: "online-2026-12-01", ActionID: "h1", Kind: "hold"}}, Results: results,
		Rows: dropSink{}, Events: dropEvents{}, Now: func() time.Time { return time.Unix(0, 0) },
	}
	in := executeInput{RunID: "online-2026-12-01", Kind: "hold", ActionID: "h1", Event: "timeout"}
	if _, err := executeKind(context.Background(), deps, in); err != nil || len(results.got) != 1 || results.got[0].Kind != "timeout" {
		t.Fatalf("results %+v err %v", results.got, err)
	}
}

func TestExecuteAsksSendsOnlineHoldAsksWithoutARunItem(t *testing.T) {
	deps, _ := buildDeps(t, nil)
	actions := &noActions{}
	deps.executors, deps.ask = fakeExecutors{}, ask.Deps{Actions: actions}
	in := executeInput{RunID: "online-2026-12-01", Kind: "ask", Event: ask.EventOnline, ProgramID: "fraud-check"}
	if _, err := executeKind(context.Background(), deps, in); err != nil || actions.listed != 1 {
		t.Fatalf("listed %d, err %v", actions.listed, err)
	}
	in.ProgramID = ""
	if _, err := executeKind(context.Background(), deps, in); err == nil {
		t.Fatal("an online ask without a program must read the run item")
	}
}
