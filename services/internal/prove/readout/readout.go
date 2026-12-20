package readout

import (
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"time"

	"github.com/quannh0308/ceap/services/internal/act/chooser"
	"github.com/quannh0308/ceap/services/internal/act/program"
)

const (
	MinArmOutcomes     = 30
	MaxWindowDays      = 365
	DefaultWindowDays  = 28
	StatusOK           = "ok"
	StatusInsufficient = "insufficient_data"
	WarnHoldoutDrift   = "holdout_drift"
	driftSubjects      = 100_000
	driftTolerance     = 0.01
	z95                = 1.96
	dayLayout          = "2006-01-02"
	armTreated         = "treated"
	armHoldout         = "holdout"
	armChallenger      = "challenger"
	kindAsk            = "ask"
	kindAutoFill       = "auto_fill"
	filter             = `program = ? AND run_day BETWEEN CAST(? AS DATE) AND CAST(? AS DATE)`
	armsSQL            = `SELECT arm, count(DISTINCT subject), count(DISTINCT CASE WHEN success THEN subject END), bool_or(replayed) FROM outcomes WHERE ` + filter + ` AND final%s GROUP BY arm`
	kindsSQL           = `SELECT kind, count(*), count_if(success) FROM outcomes WHERE ` + filter + ` AND final AND arm = 'treated' AND status = 'executed'%s GROUP BY kind`
	subjectsSQL        = `SELECT arm, count(DISTINCT subject) FROM outcomes WHERE ` + filter + `%s GROUP BY arm`
	budgetSQL          = `SELECT count_if(status = 'executed'), count_if(status = 'deferred') FROM actions WHERE program = ? AND NOT dry_run AND kind = 'ask' AND CAST(chosen_at AS DATE) BETWEEN CAST(? AS DATE) AND CAST(? AS DATE)`
	versionFilter      = ` AND program_version = ?`
)

// Queries are the readout's query texts; a cached readout keyed by them is read again when one changes.
var Queries = armsSQL + kindsSQL + subjectsSQL + budgetSQL

var (
	ErrInvalidWindow = errors.New("invalid_window")
	ErrBadRow        = errors.New("bad readout row")
	programPattern   = regexp.MustCompile(`^[a-z][a-z0-9-]{2,39}$`)
)

type Row []string

type QueryRunner interface {
	RunQuery(ctx context.Context, sql string, params []string) ([]Row, error)
}

type Window struct {
	From, To string
	Version  int
}

type Extras struct {
	Masked        []chooser.MaskedCheck
	EnrichMasked  []chooser.MaskedCheck
	OrganicFactor float64
	ReplayAUC     *float64
	Champion      *Champion
}

type ArmStats struct {
	Outcomes, Successes int
	Rate                float64
}

type Uplift struct {
	Abs  float64
	CI95 [2]float64
}

type KindStats struct {
	Kind           string
	Executed       int
	SuccessRate    float64
	AnswersPer1000 *float64
}

type Autofill struct {
	MaskedAccuracy, ExpectedCorrectRate float64
	Checked                             int
}

// Grounded is the masked accuracy of grounded enrich fills, next to auto-fill's for the Gate C comparison.
type Grounded struct {
	MaskedAccuracy, Coverage float64
	Checked                  int
}

type BudgetUse struct {
	Key            string
	Used, Deferred int
}

type HoldoutShare struct {
	Target, Actual float64
}

type Readout struct {
	ProgramID, Metric, Status string
	Window                    Window
	Arms                      map[string]ArmStats
	Uplift                    *Uplift
	Kinds                     []KindStats
	Autofill                  *Autofill
	Enrich                    *Grounded
	Budget                    []BudgetUse
	HoldoutShare              HoldoutShare
	Replayed                  bool
	ReplayAUC, OrganicFactor  *float64
	Model                     *ModelSection
	Fraud                     *Fraud
	TimeToFix                 *TimeToFix
	Delivery                  *Delivery
	Value                     *Value
	Warnings                  []string
}

func ResolveWindow(from, to string, version int, today time.Time) (Window, error) {
	end, start := today.UTC(), today.UTC().AddDate(0, 0, -DefaultWindowDays)
	var err error
	if to != "" {
		if end, err = time.Parse(dayLayout, to); err != nil {
			return Window{}, fmt.Errorf("to %q: %w", to, ErrInvalidWindow)
		}
	}
	if from != "" {
		if start, err = time.Parse(dayLayout, from); err != nil {
			return Window{}, fmt.Errorf("from %q: %w", from, ErrInvalidWindow)
		}
	}
	if start.After(end) || end.Sub(start) > MaxWindowDays*24*time.Hour {
		return Window{}, fmt.Errorf("from %s to %s: %w", start.Format(dayLayout), end.Format(dayLayout), ErrInvalidWindow)
	}
	return Window{From: start.Format(dayLayout), To: end.Format(dayLayout), Version: version}, nil
}

func buildParams(programID string, w Window) (params []string, extra string, err error) {
	if !programPattern.MatchString(programID) {
		return nil, "", fmt.Errorf("program %q: %w", programID, ErrInvalidWindow)
	}
	params = []string{quote(programID), quote(w.From), quote(w.To)}
	if w.Version > 0 {
		return append(params, strconv.Itoa(w.Version)), versionFilter, nil
	}
	return params, "", nil
}

func quote(v string) string { return "'" + v + "'" }

func computeUplift(t, h ArmStats) (Uplift, bool) {
	if t.Outcomes < MinArmOutcomes || h.Outcomes < MinArmOutcomes {
		return Uplift{}, false
	}
	d := t.Rate - h.Rate
	se := math.Sqrt(t.Rate*(1-t.Rate)/float64(t.Outcomes) + h.Rate*(1-h.Rate)/float64(h.Outcomes))
	return Uplift{Abs: round(d), CI95: [2]float64{round(d - z95*se), round(d + z95*se)}}, true
}

func checkHoldoutShare(target float64, treated, holdout int) []string {
	total := treated + holdout
	if total < driftSubjects {
		return nil
	}
	if math.Abs(float64(holdout)/float64(total)-target) > driftTolerance {
		return []string{WarnHoldoutDrift}
	}
	return nil
}

func round(v float64) float64 { return math.Round(v*1000) / 1000 }

func rate(k, n int) float64 {
	if n == 0 {
		return 0
	}
	return round(float64(k) / float64(n))
}

func BuildReadout(ctx context.Context, q QueryRunner, p program.Spec, w Window, x Extras) (Readout, error) {
	params, extra, err := buildParams(p.Program, w)
	if err != nil {
		return Readout{}, err
	}
	r := Readout{ProgramID: p.Program, Metric: p.Success, Window: w, Status: StatusInsufficient, Warnings: []string{}}
	if err := readArms(ctx, q, params, extra, &r); err != nil {
		return Readout{}, err
	}
	if r.Kinds, err = readKinds(ctx, q, params, extra); err != nil {
		return Readout{}, err
	}
	if err := readShare(ctx, q, params, extra, p.Holdout, &r); err != nil {
		return Readout{}, err
	}
	if r.Budget, err = readBudget(ctx, q, params[:3], p); err != nil {
		return Readout{}, err
	}
	if uplift, ok := computeUplift(r.Arms[armTreated], r.Arms[armHoldout]); ok {
		r.Uplift, r.Status = &uplift, StatusOK
	}
	r.Autofill = buildAutofill(p, x.Masked, r.Arms[armTreated], r.Kinds)
	r.Enrich = buildGrounded(x.EnrichMasked)
	if err := readMetric(ctx, q, params, extra, p, &r); err != nil {
		return Readout{}, err
	}
	if x.Champion != nil && p.Rank != nil {
		if r.Model, err = readModel(ctx, q, params[:3], p, *x.Champion, x.ReplayAUC); err != nil {
			return Readout{}, err
		}
	}
	if r.Replayed {
		factor := x.OrganicFactor
		r.ReplayAUC, r.OrganicFactor = x.ReplayAUC, &factor
	}
	return r, nil
}

func readMetric(ctx context.Context, q QueryRunner, params []string, extra string, p program.Spec, r *Readout) error {
	var err error
	switch p.Success {
	case MetricLoss:
		r.Fraud, err = readFraud(ctx, q, params, extra)
	case MetricTimeToFix:
		r.TimeToFix, err = readTimeToFix(ctx, q, params, extra)
	}
	if err != nil {
		return err
	}
	if r.Delivery, err = readDelivery(ctx, q, params, p); err != nil {
		return err
	}
	if r.Value, err = readValue(ctx, q, params, extra, p); err != nil {
		return err
	}
	if r.Delivery != nil && r.Delivery.Unknown > 0 {
		r.Warnings = append(r.Warnings, WarnUnknown)
	}
	return nil
}
