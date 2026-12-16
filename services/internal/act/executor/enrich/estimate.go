package enrich

import (
	"context"
	"fmt"
	"maps"
	"math"
	"slices"
	"sync"
	"time"

	"github.com/quannh0308/ceap/services/internal/act/chooser"
	"github.com/quannh0308/ceap/services/internal/act/executor/autofill"
	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/appkit/ragenrich"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

const (
	MaxCallsPerRun  = 200
	MaskedSample    = 200
	callConcurrency = 4
	maskedPrefix    = "masked:"
	usdScale        = 1e6
)

type DatasetReader interface {
	GetDatasetVersion(ctx context.Context, id string, version int) (dataset.Dataset, error)
}

type SpendStore interface {
	ReadSpend(ctx context.Context, programID string, day time.Time) (float64, error)
	AddSpend(ctx context.Context, programID string, day time.Time, usd float64) error
}

type Deps struct {
	Rows     Querier
	Profiles dataset.ProfileReader
	Datasets DatasetReader
	Apps     AppDeps
	Spend    SpendStore
	Limit    func(ctx context.Context, programID string, cost float64) error
	Costs    func(appID, name string) float64
	Catalog  string
	Now      func() time.Time
}

type Estimator struct {
	deps    Deps
	spec    program.Spec
	mu      sync.Mutex
	spent   float64
	live    bool
	summary *chooser.EnrichSummary
}

type call struct {
	d        app.Dispatcher
	run      chooser.RunRef
	actionID string
	req      ragenrich.FillRequest
}

func NewEstimator(deps Deps, spec program.Spec) *Estimator {
	return &Estimator{deps: deps, spec: spec}
}

func (e *Estimator) EstimateGaps(ctx context.Context, run chooser.RunRef, a program.Action, gaps []chooser.Gap) (map[string]chooser.Estimate, error) {
	out := make(map[string]chooser.Estimate, len(gaps))
	appID, name, _ := app.ParseChannelRef(a.AppRef())
	d, found, err := FindApp(ctx, e.deps.Apps, appID)
	if err != nil || !found {
		markAll(out, gaps, NoteNotInstalled)
		return out, err
	}
	if err := e.startSummary(ctx, run, a, e.deps.Costs(appID, name)); err != nil {
		return nil, err
	}
	byField := map[string][]chooser.Gap{}
	for _, g := range gaps {
		byField[g.Field] = append(byField[g.Field], g)
	}
	for _, field := range slices.Sorted(maps.Keys(byField)) {
		if err := e.estimateField(ctx, d, run, a, field, byField[field], out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func markAll(out map[string]chooser.Estimate, gaps []chooser.Gap, note string) {
	for _, g := range gaps {
		out[g.GapID] = chooser.Estimate{Note: note}
	}
}

func (e *Estimator) startSummary(ctx context.Context, run chooser.RunRef, a program.Action, cost float64) error {
	spent, err := e.deps.Spend.ReadSpend(ctx, run.ProgramID, e.deps.Now())
	if err != nil {
		return err
	}
	e.spent, e.live = spent, run.Mode == store.ModeLive
	e.summary = &chooser.EnrichSummary{
		MinConfidence: MinConfidenceOf(a), CostPerCallUSD: cost, CapUSD: e.spec.Arbitration.Budget[BudgetKey], NoFill: map[string]int{},
	}
	return nil
}

func (e *Estimator) estimateField(ctx context.Context, d app.Dispatcher, run chooser.RunRef, a program.Action, field string, gaps []chooser.Gap, out map[string]chooser.Estimate) error {
	t, err := e.readTable(ctx, run, field)
	if err != nil {
		return err
	}
	check, err := e.checkMasked(ctx, d, t, a, field)
	if err != nil {
		return err
	}
	e.summary.Masked = append(e.summary.Masked, check)
	if run.Mode != store.ModeLive {
		estimateDry(check, a, gaps, out)
		return nil
	}
	records, err := t.readGapRecords(ctx, e.deps.Rows, field)
	if err != nil {
		return err
	}
	return e.fillGaps(ctx, d, t, a, gaps, records, out)
}

func (e *Estimator) readTable(ctx context.Context, run chooser.RunRef, field string) (table, error) {
	cols, err := e.deps.Profiles.ReadProfile(ctx, run.DatasetID, run.DatasetVersion)
	if err != nil {
		return table{}, fmt.Errorf("read columns of %s: %w", run.DatasetID, err)
	}
	names, err := pickColumns(cols, run.SubjectColumn, field)
	if err != nil {
		return table{}, err
	}
	ds, err := e.deps.Datasets.GetDatasetVersion(ctx, run.DatasetID, run.DatasetVersion)
	if err != nil {
		return table{}, fmt.Errorf("read the schema of %s: %w", run.DatasetID, err)
	}
	return table{catalog: e.deps.Catalog, run: run, columns: names, pii: ds.Schema.PIIColumns}, nil
}

func estimateDry(check chooser.MaskedCheck, a program.Action, gaps []chooser.Gap, out map[string]chooser.Estimate) {
	p := program.ExpectedResponseOf(a)
	if check.Masked > 0 {
		p = float64(check.Correct) / float64(check.Masked)
	}
	for _, g := range gaps {
		if p <= 0 {
			out[g.GapID] = chooser.Estimate{Note: NoteNoneCorrect}
			continue
		}
		out[g.GapID] = chooser.Estimate{Applies: true, Confidence: math.Round(p*100) / 100}
	}
}

func (e *Estimator) newRequest(t table, a program.Action, subject, field string, fields map[string]string) ragenrich.FillRequest {
	topK := ragenrich.DefaultTopK
	if a.TopK != nil {
		topK = *a.TopK
	}
	return ragenrich.FillRequest{
		Index: IndexName(e.deps.Apps.Stage, t.run.ProgramID), Subject: subject, Field: field, Record: fields,
		TopK: topK, MinConfidence: MinConfidenceOf(a),
	}
}

func (e *Estimator) checkMasked(ctx context.Context, d app.Dispatcher, t table, a program.Action, field string) (chooser.MaskedCheck, error) {
	records, err := t.readMaskedRecords(ctx, e.deps.Rows, field, MaskedSample)
	if err != nil {
		return chooser.MaskedCheck{}, err
	}
	check := chooser.MaskedCheck{Field: field}
	results := make([]*ragenrich.FillResult, len(records))
	err = runLimited(ctx, callConcurrency, len(records), func(ctx context.Context, i int) error {
		r := records[i]
		c := call{d: d, run: t.run, actionID: autofill.ActionID(t.run.RunID, maskedPrefix+field+":"+r.Subject, Kind), req: e.newRequest(t, a, r.Subject, field, r.Fields)}
		c.req.Exclude = &ragenrich.Exclude{DatasetID: t.run.DatasetID, SourceID: r.Subject}
		res, _, err := e.callOne(ctx, c)
		results[i] = res
		return err
	})
	if err != nil {
		return check, err
	}
	for i, res := range results {
		scoreMasked(&check, res, records[i].Truth)
	}
	check.Accuracy, check.Coverage = ratio(check.Correct, check.Filled), ratio(check.Filled, check.Masked)
	check.SmallSample = check.Masked < autofill.MinMaskedSample
	return check, nil
}

func scoreMasked(check *chooser.MaskedCheck, res *ragenrich.FillResult, truth string) {
	if res == nil {
		return
	}
	check.Masked++
	if res.Value == nil {
		return
	}
	check.Filled++
	if NormalizeValue(*res.Value) == NormalizeValue(truth) {
		check.Correct++
	}
}

func ratio(part, whole int) float64 {
	if whole == 0 {
		return 0
	}
	return math.Round(float64(part)/float64(whole)*1000) / 1000
}
