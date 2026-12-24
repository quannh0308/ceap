package org

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/quannh0308/ceap/services/internal/platform/prices"
)

const (
	KindAI      = "ai"
	KindGlue    = "glue"
	KindAthena  = "athena"
	KindWriteup = "writeup"
	// KindSageMaker, KindBedrockBatch and KindEndpoint reserve against the stage compute budget, item kind KindCompute.
	KindSageMaker    = "sagemaker"
	KindBedrockBatch = "bedrock_batch"
	KindEndpoint     = "endpoint"
	KindCompute      = "compute"
	WriteupModelUSD  = 0.05
	WriteupQueryUSD  = 0.05
	USDPerDPUHour    = prices.GlueDPUHour
	USDPerFlexHour   = prices.GlueFlexDPUHour
	ClassFlex        = "FLEX"
	MonthLayout      = "2006-01"
	ReasonQuiet      = "quiet_hours"
	ReasonPerson30d  = "asks_per_person_30d"
	StageUnitName    = "this stage"
)

var dpuPerWorker = map[string]float64{"G.025X": 0.25, "G.1X": 1, "G.2X": 2, "G.4X": 4, "G.8X": 8, "Standard": 1}

// GlueRunUSD is the largest cost of one Glue run: its workers' DPUs times its timeout in hours times the Glue price.
func GlueRunUSD(workerType string, workers int, timeout time.Duration) float64 {
	dpu, ok := dpuPerWorker[workerType]
	if !ok {
		dpu = 1
	}
	return float64(workers) * dpu * timeout.Hours() * USDPerDPUHour
}

// DPUHourUSD is the Glue price of one DPU hour in an execution class: Flex runs cost less.
func DPUHourUSD(class string) float64 {
	if class == ClassFlex {
		return USDPerFlexHour
	}
	return USDPerDPUHour
}

var ErrOverLimit = errors.New("limit reached")

// Limits caps a unit's subtree: the AI and Glue budgets in US dollars per month and the contact rules. A nil field
// means the parent's value holds.
type Limits struct {
	AIUSDMonth       *float64
	GlueUSDMonth     *float64
	AsksPerPerson30d *int
	Quiet            *Quiet
	// AutoTrainFirst lets CEAP train a capped first model on each settled version; nil means the parent's value, on at the root.
	AutoTrainFirst *bool
	// ExperimentUSD and ExperimentTrials cap one experiment of the unit's recipes; nil means 2.00 USD and 8 trials.
	ExperimentUSD    *float64
	ExperimentTrials *int
}

const (
	MaxExperimentUSD    = 20.0
	MinExperimentUSD    = 0.01
	MaxExperimentTrials = 8
)

func checkExperiment(l Limits) error {
	if v := l.ExperimentUSD; v != nil && (*v < MinExperimentUSD || *v > MaxExperimentUSD) {
		return &FieldError{Field: "experimentUsd", Reason: fmt.Sprintf("must be from %.2f to %.2f USD", MinExperimentUSD, MaxExperimentUSD)}
	}
	if v := l.ExperimentTrials; v != nil && (*v < 1 || *v > MaxExperimentTrials) {
		return &FieldError{Field: "experimentTrials", Reason: fmt.Sprintf("must be from 1 to %d", MaxExperimentTrials)}
	}
	return nil
}

// Quiet is a window of UTC hours, from From up to To, that wraps past midnight when From is after To.
type Quiet struct {
	From int
	To   int
}

func (q Quiet) hours() [24]bool {
	var out [24]bool
	for h := q.From; h != q.To; h = (h + 1) % 24 {
		out[h] = true
	}
	return out
}

// Holds says whether an hour is inside the window.
func (q Quiet) Holds(hour int) bool { return q.hours()[hour%24] }

// Budget is one unit's spend item for one month.
type Budget struct {
	Spent    float64
	Reserved float64
}

// Reservation holds the largest cost of one Glue start on every unit in its path until the job ends.
type Reservation struct {
	ID     string
	Kind   string
	Month  string
	Units  []string
	Limits map[string]float64
	Amount float64
	Until  time.Time
}

// LimitError says which unit's limit stopped the work; an admin of that unit can raise it.
type LimitError struct {
	Kind     string
	Unit     string
	UnitName string
	Limit    float64
	Used     float64
	Estimate float64
}

// usd writes an amount in cents, and an amount under a cent as such, so a small estimate never reads as zero.
func usd(v float64) string {
	if v > 0 && v < 0.005 {
		return "under 0.01 USD"
	}
	return fmt.Sprintf("%.2f USD", v)
}

func (e *LimitError) Error() string {
	if e.Kind == KindCompute && e.Limit <= 0 {
		return "this stage has no compute budget, so no SageMaker, Bedrock batch or endpoint task starts; an owner sets limits.computeUsd in the stage config"
	}
	if e.Kind != KindAI && e.Estimate > 0 {
		return fmt.Sprintf("the %s budget of %s has %s of %s used this month and this job may cost %s; an admin of %s can raise it",
			budgetName(e.Kind), e.UnitName, usd(e.Used), usd(e.Limit), usd(e.Estimate), e.UnitName)
	}
	return fmt.Sprintf("the %s budget of %s is reached: %.2f of %.2f USD this month; an admin of %s can raise it",
		budgetName(e.Kind), e.UnitName, e.Used, e.Limit, e.UnitName)
}

func (e *LimitError) Unwrap() error { return ErrOverLimit }

func budgetName(kind string) string {
	switch kind {
	case KindAI:
		return "AI"
	case KindAthena:
		return "Athena"
	case KindWriteup:
		return "CEAP's brief"
	case KindCompute:
		return "Compute"
	}
	return "Data jobs"
}

// BudgetStore keeps the unit spend items and the Glue reservations.
type BudgetStore interface {
	ReadBudgets(ctx context.Context, units []string, kind, month string) (map[string]Budget, error)
	Reserve(ctx context.Context, r Reservation) (overUnit string, err error)
	Settle(ctx context.Context, id string, cost float64) error
	Release(ctx context.Context, id string) error
	ListReservations(ctx context.Context) ([]Reservation, error)
	AddSpend(ctx context.Context, units []string, kind, month string, usd float64) error
}

func (l Limits) budget(kind string) *float64 {
	if kind == KindAI {
		return l.AIUSDMonth
	}
	return l.GlueUSDMonth
}

// EffectiveBudget is the nearest limit on the path, from the unit up; found is false when no unit sets one.
func EffectiveBudget(t Tree, unit, kind string) (value float64, from Unit, found bool) {
	path := append(t.Ancestors(unit), Unit{})
	if u, ok := t.Unit(unit); ok {
		path[len(path)-1] = u
	}
	for i := len(path) - 1; i >= 0; i-- {
		if v := path[i].Limits().budget(kind); v != nil {
			return *v, path[i], true
		}
	}
	return 0, Unit{}, false
}

// EffectiveAutoTrain is the nearest auto-train switch on the path, from the unit up; it is on when no unit sets one.
func EffectiveAutoTrain(t Tree, unit string) (on bool, from Unit) {
	path := t.Ancestors(unit)
	if u, ok := t.Unit(unit); ok {
		path = append(path, u)
	}
	for i := len(path) - 1; i >= 0; i-- {
		if v := path[i].Limits().AutoTrainFirst; v != nil {
			return *v, path[i]
		}
	}
	return true, Unit{}
}

// Contact is the strictest contact rule on a path: the lowest asks per person and every quiet hour of any unit.
type Contact struct {
	AsksPerPerson30d int
	AsksFrom         string
	Quiet            [24]bool
	QuietFrom        []string
}

// EffectiveContact folds the contact rules of a unit and every unit above it.
func EffectiveContact(t Tree, unit string) Contact {
	var c Contact
	path := t.Ancestors(unit)
	if u, ok := t.Unit(unit); ok {
		path = append(path, u)
	}
	for _, u := range path {
		if n := u.Limits().AsksPerPerson30d; n != nil && (c.AsksFrom == "" || *n < c.AsksPerPerson30d) {
			c.AsksPerPerson30d, c.AsksFrom = *n, u.ID
		}
		if q := u.Limits().Quiet; q != nil {
			for h, on := range q.hours() {
				c.Quiet[h] = c.Quiet[h] || on
			}
			c.QuietFrom = append(c.QuietFrom, u.ID)
		}
	}
	return c
}

// QuietAt says whether an hour is quiet under this rule.
func (c Contact) QuietAt(t time.Time) bool { return c.Quiet[t.UTC().Hour()] }

func checkBudget(t Tree, u Unit, kind string, v *float64) error {
	if v == nil {
		return nil
	}
	field := kind + "UsdMonth"
	if *v < 0 || math.IsNaN(*v) {
		return &FieldError{Field: field, Reason: "must be zero or more"}
	}
	if pv, from, ok := EffectiveBudget(t, u.Parent, kind); ok && u.Parent != "" && *v > pv {
		return &FieldError{Field: field, Reason: fmt.Sprintf("must not be above the limit of %s, %.2f USD", from.Name, pv)}
	}
	for _, c := range t.Subtree(u.ID)[1:] {
		if cv := c.Limits().budget(kind); cv != nil && *cv > *v {
			return &FieldError{Field: field, Reason: fmt.Sprintf("must not be below the limit of %s, %.2f USD", c.Name, *cv)}
		}
	}
	return nil
}

func checkContact(t Tree, u Unit, l Limits) error {
	parent := EffectiveContact(t, u.Parent)
	if err := checkAsks(u, parent, l.AsksPerPerson30d); err != nil {
		return err
	}
	return checkQuiet(u, parent, l.Quiet)
}

func checkAsks(u Unit, parent Contact, n *int) error {
	switch {
	case n == nil:
		return nil
	case *n < 0:
		return &FieldError{Field: "asksPerPerson30d", Reason: "must be zero or more"}
	case u.Parent != "" && parent.AsksFrom != "" && *n > parent.AsksPerPerson30d:
		return &FieldError{Field: "asksPerPerson30d", Reason: fmt.Sprintf("must not be above %d, the rule above this unit", parent.AsksPerPerson30d)}
	}
	return nil
}

func checkQuiet(u Unit, parent Contact, q *Quiet) error {
	if q == nil {
		return nil
	}
	if q.From < 0 || q.From > 23 || q.To < 0 || q.To > 23 || q.From == q.To {
		return &FieldError{Field: "quietHours", Reason: "must be two different UTC hours from 0 to 23"}
	}
	mine := q.hours()
	for h, on := range parent.Quiet {
		if on && !mine[h] && u.Parent != "" {
			return &FieldError{Field: "quietHours", Reason: "must keep every quiet hour of the units above"}
		}
	}
	return nil
}

// SetLimits saves a unit's limits; a child limit is never above its parent's, and contact rules only get stricter.
func (m *Manager) SetLimits(ctx context.Context, sub, unitID string, l Limits) (Unit, error) {
	t, u, err := m.unitOf(ctx, unitID)
	if err != nil {
		return Unit{}, err
	}
	if _, err := m.authorize(ctx, sub, u, Administer); err != nil {
		return Unit{}, err
	}
	for _, k := range []string{KindAI, KindGlue} {
		if err := checkBudget(t, u, k, l.budget(k)); err != nil {
			return Unit{}, err
		}
	}
	if err := checkContact(t, u, l); err != nil {
		return Unit{}, err
	}
	if err := checkExperiment(l); err != nil {
		return Unit{}, err
	}
	next := u
	next.SetLimits(l)
	next.Rev = u.Rev + 1
	if err := m.Store.SaveUnits(ctx, []Unit{next}); err != nil {
		return Unit{}, err
	}
	m.Resolver.Forget()
	return next, m.record(ctx, sub, u.ID, "unit.limits", "Set the limits of "+u.Name, next)
}

// LimitView is one budget of a unit as the Limits tab shows it.
type LimitView struct {
	Kind        string
	Own         *float64
	Effective   float64
	From        string
	FromName    string
	HasLimit    bool
	Spent       float64
	Reserved    float64
	ParentLimit *float64
}

// ReadLimits reads a unit's budgets with this month's spend and reservations, and its contact rule.
func (m *Manager) ReadLimits(ctx context.Context, sub, unitID string) (Unit, []LimitView, Contact, error) {
	t, u, err := m.unitOf(ctx, unitID)
	if err != nil {
		return Unit{}, nil, Contact{}, err
	}
	if _, err := m.authorize(ctx, sub, u, Read); err != nil {
		return Unit{}, nil, Contact{}, err
	}
	r, err := m.records()
	if err != nil {
		return Unit{}, nil, Contact{}, err
	}
	month := m.Now().UTC().Format(MonthLayout)
	out := make([]LimitView, 0, 2)
	for _, k := range []string{KindAI, KindGlue} {
		b, err := r.ReadBudgets(ctx, []string{u.ID}, k, month)
		if err != nil {
			return Unit{}, nil, Contact{}, err
		}
		v := LimitView{Kind: k, Own: u.Limits().budget(k), Spent: b[u.ID].Spent, Reserved: b[u.ID].Reserved}
		v.Effective, _, v.HasLimit = EffectiveBudget(t, u.ID, k)
		if _, from, ok := EffectiveBudget(t, u.ID, k); ok {
			v.From, v.FromName = from.ID, from.Name
		}
		if pv, _, ok := EffectiveBudget(t, u.Parent, k); ok && u.Parent != "" {
			v.ParentLimit = &pv
		}
		out = append(out, v)
	}
	return u, out, EffectiveContact(t, u.ID), nil
}

// Limiter is the one check every automatic start uses. StageGlueUSD is the stage's data jobs limit: it holds on the
// root unit when no unit on the path sets a Glue limit, and on the whole stage before it has units.
type Limiter struct {
	Resolver     *Resolver
	Budgets      BudgetStore
	Now          func() time.Time
	NewID        func() string
	StageGlueUSD float64
	// StageComputeUSD is the stage's all-compute budget: Glue spend counts against it and SageMaker, Bedrock batch and
	// endpoint tasks reserve under it. Zero means none of those tasks starts; Glue keeps StageGlueUSD alone.
	StageComputeUSD float64
}

// IsComputeKind says whether a task kind reserves against the stage compute budget alone.
func IsComputeKind(kind string) bool {
	return kind == KindSageMaker || kind == KindBedrockBatch || kind == KindEndpoint
}

// computeLeft is what the stage compute budget holds this month after Glue's and compute's spend and reservations.
func (l *Limiter) computeLeft(ctx context.Context, month string) (left, used float64, err error) {
	ids := []string{RootUnit}
	glue, err := l.Budgets.ReadBudgets(ctx, ids, KindGlue, month)
	if err != nil {
		return 0, 0, err
	}
	compute, err := l.Budgets.ReadBudgets(ctx, ids, KindCompute, month)
	if err != nil {
		return 0, 0, err
	}
	used = glue[RootUnit].Spent + glue[RootUnit].Reserved + compute[RootUnit].Spent + compute[RootUnit].Reserved
	return l.StageComputeUSD - used, used, nil
}

func (l *Limiter) computeError(used, cost float64) *LimitError {
	return &LimitError{Kind: KindCompute, Unit: RootUnit, UnitName: StageUnitName, Limit: l.StageComputeUSD, Used: used, Estimate: cost}
}

// CheckCompute is the preflight: it refuses work whose estimate would pass what the compute budget has left, and
// reserves nothing.
func (l *Limiter) CheckCompute(ctx context.Context, cost float64) error {
	if l == nil || l.Budgets == nil {
		return nil
	}
	if l.StageComputeUSD <= 0 {
		return l.computeError(0, cost)
	}
	left, used, err := l.computeLeft(ctx, l.Now().UTC().Format(MonthLayout))
	if err != nil {
		return err
	}
	if cost > left {
		return l.computeError(used, cost)
	}
	return nil
}

// reserveCompute holds a compute task's largest cost on the stage. shortcut: Glue spend is read, then the compute item
// is written under the limit left, so a Glue start between the two can pass the budget by its own reservation; upgrade
// to one transaction over both items when a stage runs many at once.
func (l *Limiter) reserveCompute(ctx context.Context, cost float64, until time.Time) (string, error) {
	if l.StageComputeUSD <= 0 {
		return "", l.computeError(0, cost)
	}
	month := l.Now().UTC().Format(MonthLayout)
	left, used, err := l.computeLeft(ctx, month)
	if err != nil {
		return "", err
	}
	if cost > left {
		return "", l.computeError(used, cost)
	}
	compute, err := l.Budgets.ReadBudgets(ctx, []string{RootUnit}, KindCompute, month)
	if err != nil {
		return "", err
	}
	own := compute[RootUnit].Spent + compute[RootUnit].Reserved
	r := Reservation{ID: l.NewID(), Kind: KindCompute, Month: month, Amount: cost, Until: until, Units: []string{RootUnit},
		Limits: map[string]float64{RootUnit: own + left}}
	over, err := l.Budgets.Reserve(ctx, r)
	if err != nil {
		return "", err
	}
	if over != "" {
		return "", l.computeError(used, cost)
	}
	return r.ID, nil
}

func pathOf(t Tree, unit string) []Unit {
	u, ok := t.Unit(unit)
	if !ok {
		u, _ = t.Unit(RootUnit)
	}
	return append(t.Ancestors(u.ID), u)
}

// CheckStart lets work start only when no unit on its path is over its limit. A Glue start reserves its largest cost
// on every unit in one conditional write and returns the reservation id; a model call is checked, not reserved. With
// no unit tree a Glue start is held to the stage limit on the root unit's record.
func (l *Limiter) CheckStart(ctx context.Context, unit, kind string, cost float64, until time.Time) (string, error) {
	if l == nil || l.Budgets == nil {
		return "", nil
	}
	if IsComputeKind(kind) {
		return l.reserveCompute(ctx, cost, until)
	}
	t, err := l.Resolver.Tree(ctx)
	noTree := errors.Is(err, ErrNotSetUp)
	switch {
	case noTree && (kind == KindAI || l.StageGlueUSD <= 0):
		return "", nil
	case err != nil && !noTree:
		return "", err
	}
	path := []Unit{{ID: RootUnit, Name: StageUnitName}}
	if !noTree {
		path = pathOf(t, unit)
	}
	month := l.Now().UTC().Format(MonthLayout)
	if kind == KindAI {
		return "", l.checkAI(ctx, path, month, cost)
	}
	r := Reservation{ID: l.NewID(), Kind: kind, Month: month, Amount: cost, Until: until, Limits: l.glueLimits(path)}
	for _, u := range path {
		r.Units = append(r.Units, u.ID)
		if v, ok := r.Limits[u.ID]; ok && cost > v {
			return "", l.overError(ctx, path, r, u.ID)
		}
	}
	over, err := l.Budgets.Reserve(ctx, r)
	if err != nil || over == "" {
		return r.ID, err
	}
	return "", l.overError(ctx, path, r, over)
}

// glueLimits is each unit's own Glue limit on the path; the stage limit holds on the root when no unit sets one.
func (l *Limiter) glueLimits(path []Unit) map[string]float64 {
	out := map[string]float64{}
	for _, u := range path {
		if v := u.Limits().GlueUSDMonth; v != nil {
			out[u.ID] = *v
		}
	}
	if len(out) == 0 && l.StageGlueUSD > 0 {
		out[path[0].ID] = l.StageGlueUSD
	}
	return out
}

func (l *Limiter) overError(ctx context.Context, path []Unit, r Reservation, unit string) error {
	b, err := l.Budgets.ReadBudgets(ctx, []string{unit}, r.Kind, r.Month)
	if err != nil {
		return err
	}
	e := &LimitError{Kind: r.Kind, Unit: unit, Used: b[unit].Spent + b[unit].Reserved, Limit: r.Limits[unit], Estimate: r.Amount}
	for _, u := range path {
		if u.ID == unit {
			e.UnitName = u.Name
		}
	}
	return e
}

func (l *Limiter) checkAI(ctx context.Context, path []Unit, month string, cost float64) error {
	ids := make([]string, 0, len(path))
	for _, u := range path {
		ids = append(ids, u.ID)
	}
	b, err := l.Budgets.ReadBudgets(ctx, ids, KindAI, month)
	if err != nil {
		return err
	}
	for _, u := range path {
		if v := u.Limits().AIUSDMonth; v != nil && b[u.ID].Spent+cost > *v {
			return &LimitError{Kind: KindAI, Unit: u.ID, UnitName: u.Name, Limit: *v, Used: b[u.ID].Spent}
		}
	}
	return nil
}

// AddSpend adds a real cost to the unit and every unit above it.
func (l *Limiter) AddSpend(ctx context.Context, unit, kind string, usd float64) error {
	if l == nil || l.Budgets == nil || usd <= 0 {
		return nil
	}
	t, err := l.Resolver.Tree(ctx)
	if errors.Is(err, ErrNotSetUp) {
		return nil
	}
	if err != nil {
		return err
	}
	ids := []string{}
	for _, u := range pathOf(t, unit) {
		ids = append(ids, u.ID)
	}
	return l.Budgets.AddSpend(ctx, ids, kind, l.Now().UTC().Format(MonthLayout), usd)
}

// Settle moves a finished job's real cost to spent and removes its reservation.
func (l *Limiter) Settle(ctx context.Context, id string, cost float64) error {
	if l == nil || l.Budgets == nil || id == "" {
		return nil
	}
	return l.Budgets.Settle(ctx, id, cost)
}

// Release removes a reservation whose job never started.
func (l *Limiter) Release(ctx context.Context, id string) error {
	if l == nil || l.Budgets == nil || id == "" {
		return nil
	}
	return l.Budgets.Release(ctx, id)
}

// ReleaseLost releases every reservation whose job is past its timeout without an end; the daily sweep calls it.
func (l *Limiter) ReleaseLost(ctx context.Context) (int, error) {
	if l == nil || l.Budgets == nil {
		return 0, nil
	}
	rs, err := l.Budgets.ListReservations(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, r := range rs {
		if l.Now().After(r.Until) {
			if err := l.Budgets.Release(ctx, r.ID); err != nil {
				return n, err
			}
			n++
		}
	}
	return n, nil
}

// ReadStageGlueUSD is the stage's data jobs limit from CEAP_DATA_JOBS_USD; 0 when it is not a positive number.
func ReadStageGlueUSD(getenv func(string) string) float64 {
	v, err := strconv.ParseFloat(getenv("CEAP_DATA_JOBS_USD"), 64)
	if err != nil || v <= 0 {
		return 0
	}
	return v
}

// ReadStageComputeUSD is the stage's compute budget from CEAP_COMPUTE_USD; 0 when it is not a positive number.
func ReadStageComputeUSD(getenv func(string) string) float64 {
	v, err := strconv.ParseFloat(getenv("CEAP_COMPUTE_USD"), 64)
	if err != nil || v <= 0 {
		return 0
	}
	return v
}

// AutoTrainOf is the auto-train switch that holds for an object's owning unit; it is on when the object has no unit yet.
func (m *Manager) AutoTrainOf(ctx context.Context, kind, id string) (bool, error) {
	unit, err := UnitOf(ctx, m.Records, kind, id)
	if err != nil {
		return false, err
	}
	t, err := m.Resolver.Tree(ctx)
	if err != nil {
		return false, err
	}
	on, _ := EffectiveAutoTrain(t, unit)
	return on, nil
}

// AutoTrainView is the switch that holds on a unit and the unit that sets it, empty when no unit does.
func (m *Manager) AutoTrainView(ctx context.Context, unitID string) (bool, Unit, error) {
	t, _, err := m.unitOf(ctx, unitID)
	if err != nil {
		return false, Unit{}, err
	}
	on, from := EffectiveAutoTrain(t, unitID)
	return on, from, nil
}
