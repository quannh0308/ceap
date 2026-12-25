// Package gate is the budget check every state machine runs just before a Glue job, a copy or a heavy query: it
// reserves the run's largest cost on the owner unit's path, or refuses the step before anything starts.
package gate

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/quannh0308/ceap/services/internal/platform/org"
)

const (
	OpReserve = "reserve"
	OpSettle  = "settle"
	OpRelease = "release"
	// OpPreflight checks a whole run's estimate against the compute budget before any of it starts; it reserves nothing.
	OpPreflight = "preflight"
)

var ErrBadRequest = errors.New("bad gate request")

// Record names the item that keeps the step's estimate, actual cost and any refusal: a version, import or run item.
type Record struct {
	PK string `json:"pk"`
	SK string `json:"sk"`
}

// Request is one gate state's input. A Glue step gives its workers and timeout; a copy or a query gives its USD
// estimate and a timeout.
type Request struct {
	Op             string  `json:"op"`
	Unit           string  `json:"unit"`
	Job            string  `json:"job"`
	Step           string  `json:"step"`
	WorkerType     string  `json:"workerType"`
	ExecutionClass string  `json:"executionClass"`
	Workers        int     `json:"workers"`
	TimeoutMinutes int     `json:"timeoutMinutes"`
	USD            float64 `json:"usd"`
	CapUSD         float64 `json:"capUsd"`
	Record         *Record `json:"record"`
	Reservation    string  `json:"reservation"`
	Cost           float64 `json:"cost"`
	// Kind is the budget kind the step reserves under: glue unless the step names athena.
	Kind string `json:"kind,omitempty"`
	// GlueRun is the finished Glue job run a settle measures its cost from; without it the settle takes Cost.
	GlueRun *GlueRun `json:"glueRun,omitempty"`
}

// GlueRun is what a Glue job run reports about its size, as startJobRun.sync returns it.
type GlueRun struct {
	DPUSeconds     float64 `json:"DPUSeconds"`
	ExecutionTime  int     `json:"ExecutionTime"`
	MaxCapacity    float64 `json:"MaxCapacity"`
	ExecutionClass string  `json:"ExecutionClass"`
	Attempt        int     `json:"Attempt"`
}

// glueMinSeconds is the shortest run Glue bills.
const glueMinSeconds = 60

// Measured is the run's own DPU seconds, else its run time (at least the minute Glue bills) times its capacity, and
// their price at the run's class rate.
func (g GlueRun) Measured() (dpuSeconds, usd float64) {
	dpuSeconds = g.DPUSeconds
	if dpuSeconds == 0 {
		dpuSeconds = float64(max(g.ExecutionTime, glueMinSeconds)) * g.MaxCapacity
	}
	return dpuSeconds, dpuSeconds / 3600 * org.DPUHourUSD(g.ExecutionClass)
}

// Response carries the reservation id the next state passes to its job.
type Response struct {
	Reservation string  `json:"reservation"`
	USD         float64 `json:"usd"`
}

// BudgetRefused is a step the budget stopped; its name is the error the state machines catch.
type BudgetRefused struct {
	Unit     string  `json:"unit"`
	UnitName string  `json:"unitName"`
	Limit    float64 `json:"limit"`
	Used     float64 `json:"used"`
	Estimate float64 `json:"estimate"`
	Step     string  `json:"step"`
	Message  string  `json:"message"`
}

func (e *BudgetRefused) Error() string { return e.Message }

// Actual is what one step really took: its cost and, when known, its start, end, run time and attempt.
type Actual struct {
	USD, DPUSeconds    float64
	StartedAt, EndedAt time.Time
	RunSeconds         int
	Attempt            int
}

// Costs writes what a gate decided on the step's item.
type Costs interface {
	RecordEstimate(ctx context.Context, pk, sk, step, reservation string, usd float64, at time.Time) error
	RecordActual(ctx context.Context, pk, sk, step string, a Actual) error
	RecordRefusal(ctx context.Context, pk, sk string, r BudgetRefused, at time.Time) error
}

// Gate checks and settles the reservations of state machine steps.
type Gate struct {
	Limits *org.Limiter
	Costs  Costs
	Now    func() time.Time
}

func (g Gate) Handle(ctx context.Context, r Request) (Response, error) {
	switch r.Op {
	case "", OpReserve:
		return g.reserve(ctx, r)
	case OpSettle:
		a := Actual{USD: r.Cost, EndedAt: g.Now().UTC()}
		if r.GlueRun != nil {
			a.DPUSeconds, a.USD = r.GlueRun.Measured()
			a.RunSeconds, a.Attempt = r.GlueRun.ExecutionTime, r.GlueRun.Attempt
		}
		if err := g.Limits.Settle(ctx, r.Reservation, a.USD); err != nil {
			return Response{}, err
		}
		return Response{Reservation: r.Reservation, USD: a.USD}, g.recordActual(ctx, r, a)
	case OpRelease:
		return Response{Reservation: r.Reservation}, g.Limits.Release(ctx, r.Reservation)
	case OpPreflight:
		return g.preflight(ctx, r)
	}
	return Response{}, fmt.Errorf("%w: op %q", ErrBadRequest, r.Op)
}

// Amount is the step's largest cost: the given estimate for a copy or a query, else the run's workers and timeout.
func Amount(r Request) float64 {
	if r.USD > 0 {
		return r.USD
	}
	usd := org.GlueRunUSD(r.WorkerType, r.Workers, time.Duration(r.TimeoutMinutes)*time.Minute)
	return usd * org.DPUHourUSD(r.ExecutionClass) / org.USDPerDPUHour
}

func (g Gate) reserve(ctx context.Context, r Request) (Response, error) {
	if r.TimeoutMinutes <= 0 || (r.USD <= 0 && r.Workers <= 0) {
		return Response{}, fmt.Errorf("%w: %s needs a timeout and workers or an estimate", ErrBadRequest, r.Step)
	}
	usd := Amount(r)
	if r.CapUSD > 0 && usd > r.CapUSD {
		return Response{}, g.refuseCap(ctx, r, usd)
	}
	kind := org.KindGlue
	if r.Kind == org.KindAthena || org.IsComputeKind(r.Kind) {
		kind = r.Kind
	}
	id, err := g.Limits.CheckStart(ctx, r.Unit, kind, usd, g.Now().Add(time.Duration(r.TimeoutMinutes)*time.Minute))
	var limit *org.LimitError
	if errors.As(err, &limit) {
		return Response{}, g.refuse(ctx, r, limit)
	}
	if err != nil {
		return Response{}, fmt.Errorf("check the budget of %s: %w", r.Step, err)
	}
	if r.Record != nil {
		if err := g.Costs.RecordEstimate(ctx, r.Record.PK, r.Record.SK, r.Step, id, usd, g.Now().UTC()); err != nil {
			return Response{}, errors.Join(err, g.Limits.Release(ctx, id))
		}
	}
	return Response{Reservation: id, USD: usd}, nil
}

func (g Gate) refuse(ctx context.Context, r Request, limit *org.LimitError) error {
	refused := &BudgetRefused{Unit: limit.Unit, UnitName: limit.UnitName, Limit: limit.Limit, Used: limit.Used,
		Estimate: limit.Estimate, Step: r.Step, Message: r.Step + " did not start: " + limit.Error()}
	if r.Record == nil {
		return refused
	}
	if err := g.Costs.RecordRefusal(ctx, r.Record.PK, r.Record.SK, *refused, g.Now()); err != nil {
		slog.ErrorContext(ctx, "the refusal was not recorded", "step", r.Step, "pk", r.Record.PK, "error", err.Error())
	}
	return refused
}

// refuseCap stops a run whose largest cost passes its own cap, such as the 0.50 USD of a first model.
func (g Gate) refuseCap(ctx context.Context, r Request, usd float64) error {
	refused := &BudgetRefused{Unit: r.Unit, Limit: r.CapUSD, Estimate: usd, Step: r.Step,
		Message: fmt.Sprintf("%s did not start: its largest cost %.2f USD is over the %.2f USD cap of this run", r.Step, usd, r.CapUSD)}
	if r.Record != nil {
		if err := g.Costs.RecordRefusal(ctx, r.Record.PK, r.Record.SK, *refused, g.Now()); err != nil {
			slog.ErrorContext(ctx, "the refusal was not recorded", "step", r.Step, "pk", r.Record.PK, "error", err.Error())
		}
	}
	return refused
}

func (g Gate) recordActual(ctx context.Context, r Request, a Actual) error {
	if r.Record == nil || r.Step == "" {
		return nil
	}
	return g.Costs.RecordActual(ctx, r.Record.PK, r.Record.SK, r.Step, a)
}

func (g Gate) preflight(ctx context.Context, r Request) (Response, error) {
	if r.USD <= 0 {
		return Response{}, fmt.Errorf("%w: the preflight of %s needs an estimate", ErrBadRequest, r.Step)
	}
	err := g.Limits.CheckCompute(ctx, r.USD)
	var limit *org.LimitError
	if errors.As(err, &limit) {
		return Response{}, g.refuse(ctx, r, limit)
	}
	if err != nil {
		return Response{}, fmt.Errorf("check the compute budget of %s: %w", r.Step, err)
	}
	return Response{USD: r.USD}, nil
}
