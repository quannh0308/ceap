// Package analyst asks a language model for ideas about one dataset version and checks every idea with code. The
// model reads a brief built by code, holds no raw row and no key, and proposes typed checks: spec 47 plans, finder
// reads and curated answers. Code runs each check on data the brief did not hold and sets the verdict.
package analyst

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/quannh0308/ceap/services/internal/understand/askceap"
)

const (
	MaxIdeas    = 12
	MaxChecks   = 2
	MaxClaimLen = 300

	KindCompare      = "compare"
	KindTrend        = "trend"
	KindShare        = "share"
	KindContribution = "contribution"
	KindForecast     = "forecast"
	KindGroup        = "group"
	KindFlag         = "flag"
	KindCurated      = "curated"

	ExpectUp   = "up"
	ExpectDown = "down"

	AgainstCity = "city"

	FinderForecast = "forecast"
	FinderSegments = "segments"
	FinderAnomaly  = "anomalies"
	FinderChanges  = "changes"
)

// planKinds read spec 47 plans; finderKinds read one finder's output table.
var (
	planKinds   = []string{KindCompare, KindTrend, KindShare}
	finderKinds = map[string]string{KindContribution: FinderChanges, KindForecast: FinderForecast, KindGroup: FinderSegments, KindFlag: FinderAnomaly}
)

// Idea is one hypothesis the analyst proposes: a claim in words and the typed checks code runs.
type Idea struct {
	Claim  string  `json:"claim"`
	Kind   string  `json:"kind"`
	Checks []Check `json:"checks"`
}

// Check is one typed input: exactly one of a spec 47 plan, a finder read or a curated answer, with the direction the
// idea expects.
type Check struct {
	Plan    *askceap.Plan `json:"plan,omitempty"`
	Finder  *FinderRead   `json:"finder,omitempty"`
	Curated string        `json:"curated,omitempty"`
	Expect  string        `json:"expect"`
	Against string        `json:"against,omitempty"`
}

// FinderRead reads one finder's judged output for the dataset version; Filters hold only that finder's read columns.
type FinderRead struct {
	Finder  string           `json:"finder"`
	Dataset string           `json:"dataset"`
	Measure string           `json:"measure,omitempty"`
	Filters []askceap.Filter `json:"filters,omitempty"`
}

type reply struct {
	Hypotheses []Idea `json:"hypotheses"`
}

// ParseIdeas reads the model's reply, allowing text around one JSON object, and refuses a reply that breaks the
// hypothesis schema. The error says what to repair.
func ParseIdeas(text string) ([]Idea, error) {
	start, end := strings.Index(text, "{"), strings.LastIndex(text, "}")
	if start < 0 || end < start {
		return nil, errors.New("the reply holds no JSON object")
	}
	dec := json.NewDecoder(strings.NewReader(text[start : end+1]))
	dec.DisallowUnknownFields()
	var r reply
	if err := dec.Decode(&r); err != nil {
		return nil, fmt.Errorf("read the reply: %w", err)
	}
	if len(r.Hypotheses) == 0 || len(r.Hypotheses) > MaxIdeas {
		return nil, fmt.Errorf("the reply holds %d hypotheses; send 1 to %d", len(r.Hypotheses), MaxIdeas)
	}
	for i := range r.Hypotheses {
		if err := r.Hypotheses[i].validate(); err != nil {
			return nil, fmt.Errorf("hypothesis %d: %w", i+1, err)
		}
	}
	return r.Hypotheses, nil
}

// equalByDefault reads a filter with no op as equal to its value, as the model often writes one.
func equalByDefault(c *Check) {
	var fs []askceap.Filter
	switch {
	case c.Plan != nil:
		fs = c.Plan.Filters
	case c.Finder != nil:
		fs = c.Finder.Filters
	}
	for i := range fs {
		if fs[i].Op == "" {
			fs[i].Op = "="
		}
	}
}

func (h *Idea) validate() error {
	h.Claim = strings.TrimSpace(h.Claim)
	if h.Claim == "" || len(h.Claim) > MaxClaimLen {
		return fmt.Errorf("the claim must hold 1 to %d characters", MaxClaimLen)
	}
	if len(h.Checks) == 0 || len(h.Checks) > MaxChecks {
		return fmt.Errorf("send 1 to %d checks", MaxChecks)
	}
	for i := range h.Checks {
		if err := h.Checks[i].validate(h.Kind); err != nil {
			return fmt.Errorf("check %d: %w", i+1, err)
		}
	}
	if h.Kind == KindCompare && len(h.Checks) == 1 && h.Checks[0].Against == "" {
		return errors.New(`kind compare needs two plans, or one plan with "against": "city"`)
	}
	return nil
}

func (c *Check) validate(kind string) error {
	equalByDefault(c)
	if c.Expect != ExpectUp && c.Expect != ExpectDown {
		return fmt.Errorf("expect must be %q or %q", ExpectUp, ExpectDown)
	}
	if c.Against != "" && (c.Against != AgainstCity || c.Plan == nil) {
		return fmt.Errorf("against may only be %q, on a plan", AgainstCity)
	}
	switch {
	case slices.Contains(planKinds, kind):
		return need(c.Plan != nil && c.Finder == nil && c.Curated == "", "kind %s needs a plan and nothing else", kind)
	case kind == KindCurated:
		return need(c.Curated != "" && c.Plan == nil && c.Finder == nil, "kind curated needs a curated answer name and nothing else")
	}
	finder, ok := finderKinds[kind]
	if !ok {
		return fmt.Errorf("kind %q is not known", kind)
	}
	if c.Finder == nil || c.Plan != nil || c.Curated != "" || c.Finder.Finder != finder {
		return fmt.Errorf("kind %s needs a finder read of %q and nothing else", kind, finder)
	}
	return need(c.Finder.Dataset != "", "a finder read needs its dataset")
}

func need(ok bool, format string, args ...any) error {
	if ok {
		return nil
	}
	return fmt.Errorf(format, args...)
}
