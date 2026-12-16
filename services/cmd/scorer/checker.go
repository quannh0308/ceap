package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"time"

	"github.com/quannh0308/ceap/services/internal/act/arbiter"
	"github.com/quannh0308/ceap/services/internal/act/chooser"
	"github.com/quannh0308/ceap/services/internal/act/executor/hold"
	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

const (
	ReasonAbove        = "score_above_threshold"
	ReasonBelow        = "score_below_threshold"
	ReasonHoldout      = "holdout"
	ReasonNotApproved  = "program_not_approved"
	ReasonBudgetFull   = "hold_budget_exhausted"
	ReasonScoringError = "scoring_error"
	statusChosen       = "chosen"
	onlineRunPrefix    = "online-"
	fieldFraudDecision = "fraud_decision"
	onErrorHold        = "hold"
)

var errNoHoldAction = errors.New("the program has no hold action")

type ProgramReader interface {
	GetLatestProgram(ctx context.Context, id string) (program.Version, error)
}

type ApprovalReader interface {
	HasApprovedRun(ctx context.Context, programID string) (bool, error)
}

type ActionWriter interface {
	PutActions(ctx context.Context, items []store.Action) (int, error)
}

type Checker struct {
	Programs  ProgramReader
	Approvals ApprovalReader
	Champions *ChampionCache
	Budgets   arbiter.BudgetStore
	Actions   ActionWriter
	Holds     hold.Deps
	Asks      AskSender
	NewID     func() string
	Now       func() time.Time
}

type checkPlan struct {
	spec   program.Spec
	action program.Action
}

func (c *Checker) CheckPayment(ctx context.Context, programID string, p gen.Payment) (gen.CheckDecision, error) {
	plan, err := c.readPlan(ctx, programID)
	if err != nil {
		return gen.CheckDecision{}, err
	}
	approved, err := c.Approvals.HasApprovedRun(ctx, programID)
	if err != nil {
		return gen.CheckDecision{}, err
	}
	if !approved {
		return gen.CheckDecision{Decision: gen.Allow, Reason: ReasonNotApproved}, nil
	}
	e, version, err := c.Champions.Read(ctx, plan.spec.Rank.Model)
	if err != nil {
		slog.ErrorContext(ctx, "scoring failed", "program", programID, "transactionId", p.TransactionId, "error", err)
		return c.applyOnError(ctx, plan, p)
	}
	score := e.Predict(buildFraudFeatures(p))
	d := gen.CheckDecision{Decision: gen.Allow, Score: score, ModelVersion: version, Reason: ReasonBelow}
	if score < *plan.action.MinScore {
		return d, nil
	}
	if chooser.AssignArm(programID, buildPaymentKey(p), plan.spec.Holdout) == chooser.ArmHoldout {
		d.Reason = ReasonHoldout
		return d, c.recordHeldOut(ctx, plan, p, score)
	}
	return c.placeHold(ctx, plan, p, d)
}

func (c *Checker) readPlan(ctx context.Context, programID string) (checkPlan, error) {
	v, err := c.Programs.GetLatestProgram(ctx, programID)
	if errors.Is(err, program.ErrProgramNotFound) {
		return checkPlan{}, fmt.Errorf("check %s: %w", programID, dataset.ErrNotFound)
	}
	if err != nil {
		return checkPlan{}, err
	}
	b, problems := program.ParseBundle([]byte(v.SpecYAML), []byte(v.GapsSQL))
	if len(problems) > 0 {
		return checkPlan{}, fmt.Errorf("check %s: %w", programID, &program.ProblemsError{Problems: problems})
	}
	for i := range b.Spec.Actions {
		a := &b.Spec.Actions[i]
		if a.Kind == hold.Kind && a.MinScore != nil && b.Spec.Rank != nil {
			return checkPlan{spec: b.Spec, action: *a}, nil
		}
	}
	return checkPlan{}, fmt.Errorf("check %s: %w: %w", programID, errNoHoldAction, dataset.ErrNotFound)
}

func (c *Checker) applyOnError(ctx context.Context, plan checkPlan, p gen.Payment) (gen.CheckDecision, error) {
	d := gen.CheckDecision{Decision: gen.Allow, Reason: ReasonScoringError}
	if plan.action.OnError != onErrorHold {
		return d, nil
	}
	held, err := c.placeHold(ctx, plan, p, d)
	held.Reason = ReasonScoringError
	return held, err
}

func (c *Checker) buildAction(plan checkPlan, p gen.Payment, score float64, status string) store.Action {
	now := c.Now().UTC()
	return store.Action{
		RunID: onlineRunPrefix + arbiter.UTCDay(now), ActionID: c.NewID(), ProgramID: plan.spec.Program,
		GapID: buildPaymentKey(p), Subject: buildPaymentKey(p), Value: p.TransactionId, Field: fieldFraudDecision, Kind: hold.Kind,
		Status: status, Source: "scorer", PersonKey: p.NameOrig, Confidence: score, PSuccess: score,
	}
}

func (c *Checker) recordHeldOut(ctx context.Context, plan checkPlan, p gen.Payment, score float64) error {
	_, err := c.Actions.PutActions(ctx, []store.Action{c.buildAction(plan, p, score, chooser.StatusHeldOut)})
	return err
}

func (c *Checker) placeHold(ctx context.Context, plan checkPlan, p gen.Payment, d gen.CheckDecision) (gen.CheckDecision, error) {
	a := c.buildAction(plan, p, d.Score, statusChosen)
	pending := []arbiter.Pending{{Action: a, Spec: plan.spec, Priority: plan.spec.Arbitration.Priority}}
	decisions, err := arbiter.ArbitrateBatch(ctx, c.Budgets, arbiter.UTCDay(c.Now()), pending)
	if err != nil {
		return gen.CheckDecision{}, err
	}
	if decisions[0].Status != store.StatusAllowed {
		d.Reason = ReasonBudgetFull
		return d, nil
	}
	a.Status = store.StatusAllowed
	held, err := hold.ExecuteHold(ctx, c.Holds, a)
	if err != nil {
		return gen.CheckDecision{}, err
	}
	c.askHolder(ctx, plan, held)
	id := a.ActionID
	d.Decision, d.ActionId, d.Reason = gen.Hold, &id, ReasonAbove
	return d, nil
}

func buildPaymentKey(p gen.Payment) string {
	return fmt.Sprintf("%d-%s-%d", p.Step, p.NameOrig, int64(math.Round(p.Amount*100)))
}

func buildFraudFeatures(p gen.Payment) map[string]float64 {
	return map[string]float64{
		"avg_amount":           p.Amount,
		"avg_old_balance_orig": p.OldbalanceOrg,
		"avg_new_balance_orig": p.NewbalanceOrig,
		"avg_old_balance_dest": p.OldbalanceDest,
		"avg_new_balance_dest": p.NewbalanceDest,
		"avg_is_transfer":      indicate(p.Type == gen.TRANSFER),
		"avg_is_cash_out":      indicate(p.Type == gen.CASHOUT),
	}
}

func indicate(b bool) float64 {
	if b {
		return 1
	}
	return 0
}
