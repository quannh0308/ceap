package enrich

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"sync"

	"github.com/quannh0308/ceap/services/internal/act/chooser"
	"github.com/quannh0308/ceap/services/internal/act/executor/autofill"
	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/appkit/ragenrich"
	"github.com/quannh0308/ceap/services/internal/platform/org"
)

func (e *Estimator) fillGaps(ctx context.Context, d app.Dispatcher, t table, a program.Action, gaps []chooser.Gap, records map[string]Record, out map[string]chooser.Estimate) error {
	estimates := make([]chooser.Estimate, len(gaps))
	err := runLimited(ctx, callConcurrency, len(gaps), func(ctx context.Context, i int) error {
		g := gaps[i]
		rec, ok := records[g.Subject]
		switch {
		case i >= MaxCallsPerRun:
			estimates[i] = chooser.Estimate{Note: NoteOverRunLimit}
			return nil
		case !ok:
			estimates[i] = chooser.Estimate{Note: NoteNoRecord}
			return nil
		}
		c := call{d: d, run: t.run, actionID: autofill.ActionID(t.run.RunID, g.GapID, Kind), req: e.newRequest(t, a, g.Subject, g.Field, rec.Fields)}
		res, note, err := e.callOne(ctx, c)
		estimates[i] = buildEstimate(res, note)
		return err
	})
	for i, g := range gaps {
		out[g.GapID] = estimates[i]
	}
	return err
}

func buildEstimate(res *ragenrich.FillResult, note string) chooser.Estimate {
	switch {
	case note != "":
		return chooser.Estimate{Note: note}
	case res.Value == nil:
		return chooser.Estimate{Confidence: res.Confidence, Note: NoteNoFillPrefix + res.NoFill}
	}
	return chooser.Estimate{Applies: true, Confidence: res.Confidence, Value: *res.Value, Source: FormatCitations(res.Citations)}
}

func (e *Estimator) callOne(ctx context.Context, c call) (*ragenrich.FillResult, string, error) {
	var limit *org.LimitError
	if err := e.checkUnit(ctx, c.run.ProgramID); errors.As(err, &limit) {
		e.count(func(s *chooser.EnrichSummary) { s.OverBudget++ })
		slog.WarnContext(ctx, "grounded enrich call stopped by a limit", "actionId", c.actionID, "unit", limit.Unit, "error", err.Error())
		return nil, NoteOverBudget, nil
	} else if err != nil {
		return nil, "", err
	}
	if !e.reserve() {
		e.count(func(s *chooser.EnrichSummary) { s.OverBudget++ })
		return nil, NoteOverBudget, nil
	}
	reply, err := CallApp(ctx, c.d, c.actionID, Kind, c.req)
	var res ragenrich.FillResult
	if err == nil {
		res, err = ReadFill(reply)
	}
	if err != nil {
		e.release()
		slog.WarnContext(ctx, "grounded enrich call failed", "actionId", c.actionID, "error", err.Error())
		return nil, NoteAppFailed, ctx.Err()
	}
	if serr := e.settle(ctx, c.run.ProgramID, res.CostUSD); serr != nil {
		return nil, "", serr
	}
	e.count(func(s *chooser.EnrichSummary) { addResult(s, &res) })
	return &res, "", nil
}

func addResult(s *chooser.EnrichSummary, res *ragenrich.FillResult) {
	s.Calls++
	s.TokensIn += res.TokensIn
	s.TokensOut += res.TokensOut
	s.SpentUSD = math.Round((s.SpentUSD+res.CostUSD)*usdScale) / usdScale
	if res.Value == nil {
		s.NoFill[res.NoFill]++
		return
	}
	s.Fills++
}

func (e *Estimator) count(update func(s *chooser.EnrichSummary)) {
	e.mu.Lock()
	defer e.mu.Unlock()
	update(e.summary)
}

func (e *Estimator) checkUnit(ctx context.Context, programID string) error {
	if e.deps.Limit == nil {
		return nil
	}
	return e.deps.Limit(ctx, programID, e.summary.CostPerCallUSD)
}

func (e *Estimator) reserve() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.spent+e.summary.CostPerCallUSD > e.summary.CapUSD {
		return false
	}
	e.spent += e.summary.CostPerCallUSD
	return true
}

func (e *Estimator) release() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.spent -= e.summary.CostPerCallUSD
}

func (e *Estimator) settle(ctx context.Context, programID string, actual float64) error {
	e.mu.Lock()
	e.spent += actual - e.summary.CostPerCallUSD
	e.mu.Unlock()
	return e.deps.Spend.AddSpend(ctx, programID, e.deps.Now(), actual)
}

func (e *Estimator) Summarize(props []chooser.Proposal) *chooser.EnrichSummary {
	if e.summary == nil {
		return nil
	}
	s := *e.summary
	proposed := 0
	for i := range props {
		if props[i].Kind == Kind {
			proposed++
		}
	}
	if !e.live {
		s.EstimatedUSD = math.Round(float64(proposed)*s.CostPerCallUSD*usdScale) / usdScale
	}
	return &s
}

func runLimited(ctx context.Context, limit, count int, fn func(ctx context.Context, i int) error) error {
	sem := make(chan struct{}, limit)
	errs := make([]error, count)
	var wg sync.WaitGroup
	for i := range count {
		sem <- struct{}{}
		wg.Go(func() {
			defer func() { <-sem }()
			errs[i] = fn(ctx, i)
		})
	}
	wg.Wait()
	return errors.Join(errs...)
}
