package analyst

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/understand/askceap"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
)

const (
	VerdictHeld        = "held"
	VerdictDidNotHold  = "did_not_hold"
	VerdictCannotCheck = "cannot_check"
	VerdictRepeat      = "repeat"

	// DefaultMinEffect is the minimum effect size where no spec 46 band exists: 5% relative.
	DefaultMinEffect = 0.05
	// Principal is the system principal checks run as: it holds the family owner's unit and no personal grant.
	Principal   = "ceap-analyst"
	DefaultWait = 10 * time.Minute
	pollEvery   = 2 * time.Second
)

// Result is one idea with its verdict, in the shape the hypotheses record stores.
type Result struct {
	ID        string             `json:"hypothesis_id"`
	Claim     string             `json:"claim"`
	Kind      string             `json:"kind"`
	Checks    []Check            `json:"checks"`
	Verdict   string             `json:"verdict"`
	Effect    float64            `json:"effect"`
	MinEffect float64            `json:"min_effect"`
	Text      string             `json:"text"`
	Reason    string             `json:"reason"`
	Novel     bool               `json:"novel"`
	ModelID   string             `json:"model_id"`
	Numbers   map[string]float64 `json:"-"`
}

// Curated reads a curated answer CEAP already computes, such as yellow rides against for-hire pickups.
type Curated interface {
	ReadCurated(ctx context.Context, family, name string) (Outcome, bool, error)
}

// Outcome is what one check measured: the first and the last value of its measure, their keys and rows, and the
// relative change against the place-free plan when the check asked for it.
type Outcome struct {
	Measure      string
	Grain        string
	Filter       string
	FirstAt      string
	LastAt       string
	First        float64
	Last         float64
	FirstRows    int64
	LastRows     int64
	Against      *float64
	AgainstWords string
	Words        string
	// Key is the time key the series is grouped by, so a bare number key reads with its unit.
	Key string
	// ShareOf names what a share's numerator counts, so a claim on another share is known as not tested.
	ShareOf string
}

// Change is the relative change from first to last, less the change against all places when asked.
func (o *Outcome) Change() float64 {
	c := (o.Last - o.First) / math.Abs(o.First)
	if o.Against != nil {
		c -= *o.Against
	}
	return c
}

// cannot is a check code could not run, with the reason in words: no data, small cells, a refused plan or the cost.
type cannot struct{ reason string }

func (c *cannot) Error() string { return c.reason }

func cannotf(format string, args ...any) error { return &cannot{reason: fmt.Sprintf(format, args...)} }

// Checker runs every check of an idea as the principal Principal, on the family's scope, after the cut or finer
// than the brief.
type Checker struct {
	Scope   *askceap.Scope
	Runner  askceap.Runner
	Budget  askceap.Budget
	Curated Curated
	Cut     string
	Shown   []Shown
	Bands   map[string]cube.Band
	Sleep   func(ctx context.Context, d time.Duration) error
	Now     func() time.Time
	Wait    time.Duration
}

// CheckIdea runs the idea's checks and sets exactly one verdict. Only an error outside the data, such as a failed
// query start, is returned; everything the data decides is a verdict.
func (k *Checker) CheckIdea(ctx context.Context, id, modelID string, idea Idea) (Result, error) {
	r := Result{ID: id, Claim: idea.Claim, Kind: idea.Kind, Checks: idea.Checks, ModelID: modelID, MinEffect: DefaultMinEffect}
	outs := make([]Outcome, 0, len(idea.Checks))
	fromCut := k.Cut != "" && cutWords.MatchString(idea.Claim)
	if fromCut {
		r.Claim = cutWords.ReplaceAllString(idea.Claim, "${1} "+k.Cut[:min(7, len(k.Cut))])
	}
	for i := range idea.Checks {
		o, err := k.run(ctx, &idea.Checks[i], fromCut)
		var c *cannot
		if errors.As(err, &c) {
			r.Verdict, r.Reason = VerdictCannotCheck, c.reason
			return r, nil
		}
		if err != nil {
			return Result{}, err
		}
		outs = append(outs, o)
	}
	checks := idea.Checks
	if idea.Kind == KindCompare && len(outs) == 2 {
		if outs[0].FirstAt != outs[1].FirstAt || outs[0].LastAt != outs[1].LastAt {
			r.Verdict, r.Reason = VerdictCannotCheck, fmt.Sprintf("the two plans read different times (%s to %s against %s to %s)", outs[0].FirstAt, outs[0].LastAt, outs[1].FirstAt, outs[1].LastAt)
			return r, nil
		}
		checks, outs = versus(checks, outs)
	}
	k.judge(&r, checks, outs)
	return r, nil
}

// versus folds a two-plan compare into one outcome: the first plan's change less the second's, judged in the first
// plan's direction.
func versus(checks []Check, outs []Outcome) ([]Check, []Outcome) {
	o := outs[0]
	v := outs[1].Change()
	o.Against = &v
	o.AgainstWords = subject(&outs[1])
	return checks[:1], []Outcome{o}
}

func (k *Checker) run(ctx context.Context, c *Check, fromCut bool) (Outcome, error) {
	switch {
	case c.Plan != nil:
		return k.runPlan(ctx, c, fromCut)
	case c.Finder != nil:
		return k.runFinder(ctx, c.Finder)
	case k.Curated == nil:
		return Outcome{}, cannotf("no curated answer is known here")
	}
	o, ok, err := k.Curated.ReadCurated(ctx, k.Scope.Family, c.Curated)
	if err != nil {
		return Outcome{}, fmt.Errorf("read the curated answer %s: %w", c.Curated, err)
	}
	if !ok {
		return Outcome{}, cannotf("CEAP knows no curated answer %q", c.Curated)
	}
	return o, nil
}

// judge sets held, did not hold or repeat from the outcomes with verdictOf, the one rule that writes the verdict and
// its reason from the numbers the sentence shows: every check in its direction by at least the bar for its span, with
// at least cube.MinCellRows rows on each side. A claim of a share or rate that its check read as a count was not
// tested, so it cannot be checked.
func (k *Checker) judge(r *Result, checks []Check, outs []Outcome) {
	r.Numbers = map[string]float64{}
	r.Verdict = VerdictHeld
	for i := range outs {
		o, c := &outs[i], &checks[i]
		bar := k.bar(o)
		if i == 0 {
			r.Effect, r.MinEffect = o.Change(), bar.value
		}
		addNumbers(r.Numbers, o, c)
		if o.FirstRows < cube.MinCellRows || o.LastRows < cube.MinCellRows || o.First == 0 {
			r.Verdict, r.Reason = VerdictCannotCheck, fmt.Sprintf("fewer than %d rows on one side", cube.MinCellRows)
			return
		}
		if v, why := verdictOf(r.Claim, c, o, bar); v != VerdictHeld && r.Verdict == VerdictHeld {
			r.Verdict, r.Reason = v, why
		}
	}
	if why := shareUnnamed(r.Claim, outs); why != "" {
		r.Verdict, r.Reason = VerdictCannotCheck, why
		return
	}
	if claimsRate(r.Claim, outs) {
		r.Verdict, r.Reason = VerdictCannotCheck, "its claim names a share or rate, but its check read a count, so the claim was not tested"
		return
	}
	r.Text = sentence(r, outs)
	switch {
	case r.Verdict == VerdictHeld && r.Kind == KindGroup:
		r.Verdict, r.Reason = VerdictRepeat, "the brief already held the group centres"
	case r.Verdict == VerdictHeld && k.repeats(outs):
		r.Verdict, r.Reason = VerdictRepeat, "the page already shows this number"
	}
	r.Novel = r.Verdict == VerdictHeld
}

// bar is the outcome's minimum effect: its measure's noise band scaled to the span it read, else the default.
func (k *Checker) bar(o *Outcome) barRead {
	b, ok := k.Bands[o.Measure]
	return scaleBar(math.Max(math.Abs(b.LowPct), math.Abs(b.HighPct))/100, ok, o)
}

// repeats says whether an outcome's value matches a number the page already shows, by measure and filter: the same
// number read on another grain is still the same number.
func (k *Checker) repeats(outs []Outcome) bool {
	for i := range outs {
		for _, s := range k.Shown {
			o := &outs[i]
			if s.Measure == o.Measure && s.Filter == o.Filter && (near(s.Value, o.First) || near(s.Value, o.Last) || near(s.Value, o.Change())) {
				return true
			}
		}
	}
	return false
}

func near(a, b float64) bool {
	return math.Abs(a-b) <= 0.005*math.Max(math.Abs(a), math.Abs(b)) || math.Abs(a-b) < 1e-9
}

func (k *Checker) poll(ctx context.Context, id string) (rows [][]string, scanned int64, err error) {
	wait := k.Wait
	if wait == 0 {
		wait = DefaultWait
	}
	deadline := k.Now().Add(wait)
	for {
		rows, scanned, done, err := k.Runner.Poll(ctx, id)
		if err != nil {
			return nil, 0, cannotf("%s", queryFailure(err))
		}
		if done {
			return rows, scanned, nil
		}
		if !k.Now().Before(deadline) {
			return nil, 0, cannotf("the query ran longer than %s", wait)
		}
		if err := k.Sleep(ctx, pollEvery); err != nil {
			return nil, 0, err
		}
	}
}

// queryFailure says why a check query failed in plain words; the query id and the engine's text stay in the log.
func queryFailure(err error) string {
	switch msg := err.Error(); {
	case strings.Contains(msg, "TABLE_NOT_FOUND"):
		return "the finder it reads has no output for this data"
	case strings.Contains(msg, "COLUMN_NOT_FOUND"):
		return "it asked for a column the data does not have"
	}
	return "its query failed"
}
