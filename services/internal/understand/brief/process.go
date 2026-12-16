package brief

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/quannh0308/ceap/services/internal/prove/readout"
	"github.com/quannh0308/ceap/services/internal/understand/brain"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

// ClaimReader turns a brief into claims; the stage model does it in production.
type ClaimReader interface {
	ReadClaims(ctx context.Context, text string, f home.Family) ([]Claim, error)
}

// Process reads the latest brief into claims, checks each against the data and turns goal claims into goals.
func Process(ctx context.Context, r ClaimReader, q readout.QueryRunner, f home.Family, s Stored, now time.Time) Read {
	v, ok := s.Latest()
	if !ok {
		return Read{State: StateNone, Claims: []Claim{}}
	}
	out := Read{Version: v.Version, State: StateReady, ReadAt: now.UTC()}
	claims, err := r.ReadClaims(ctx, v.Text, f)
	if err != nil {
		return Read{Version: v.Version, State: StateFailed, Error: err.Error(), Claims: []Claim{}, ReadAt: now.UTC()}
	}
	p := brain.PlanOutcomes(f)
	outcomes := make([]Outcome, len(claims))
	var wg sync.WaitGroup
	for i := range claims {
		wg.Go(func() { outcomes[i] = checkClaim(ctx, q, f, p, &claims[i]) })
	}
	wg.Wait()
	for i := range claims {
		if claims[i].Kind == KindGoal {
			outcomes[i].Basis = fmt.Sprintf("counted by the label check of brief version %d on %s", v.Version, now.UTC().Format(time.DateOnly))
			out.Goals = append(out.Goals, GoalOf(claims[i], outcomes[i], f))
		}
	}
	out.Claims = claims
	return LinkRead(f, out)
}

func checkClaim(ctx context.Context, q readout.QueryRunner, f home.Family, p brain.Plan, c *Claim) Outcome {
	switch c.Kind {
	case KindDefinition:
		c.Check = CheckDefinition(ctx, q, f, *c)
	case KindGoal:
		o := BuildOutcome(ctx, q, f, p, *c)
		c.Check = goalCheck(o)
		return o
	case KindLimit:
		l := ReadLimits([]Claim{*c})[0]
		c.Check = Check{Result: CannotTest, Template: TemplateSetting, Detail: l.Reason, Numbers: []Measured{}}
		if l.Enforced {
			c.Check.Result = Confirmed
		}
	}
	return Outcome{}
}

func goalCheck(o Outcome) Check {
	out := Check{Template: TemplateOutcome, Numbers: []Measured{}, SQL: o.SQL}
	if o.Examples > 0 {
		out.Numbers = []Measured{{Name: "examples", Value: float64(o.Examples)}, {Name: "positives", Value: float64(o.Positives)}}
	}
	counted := ""
	if o.Examples > 0 {
		counted = fmt.Sprintf("%s positives in %s examples, base rate %s", count(float64(o.Positives)), count(float64(o.Examples)), share(float64(o.Positives), float64(o.Examples)))
	}
	switch {
	case o.App != "" && counted != "":
		out.Result, out.Detail = Confirmed, fmt.Sprintf("%s; %s", counted, o.Reason)
		return out
	case o.App != "":
		out.Result, out.Detail = Confirmed, o.Reason
		return out
	}
	switch o.State {
	case OutcomeBuiltIn:
		out.Result, out.Detail = Confirmed, "CEAP already learns this outcome: "+o.Label
	case OutcomeLearnable:
		out.Result = Confirmed
		out.Detail = fmt.Sprintf("the label counts %s: %s; CEAP's models can learn it", LabelWords(o), counted)
	default:
		out.Result, out.Detail = CannotTest, o.Reason
		switch {
		case o.Spec != nil && strings.Contains(o.Reason, "positives in"):
			out.Detail = fmt.Sprintf("the label counts %s; %s", LabelWords(o), o.Reason)
		case counted != "":
			out.Detail = fmt.Sprintf("%s; %s", o.Reason, counted)
		}
	}
	return out
}

var notNull = regexp.MustCompile(`(?i)^"?([A-Za-z0-9_]+)"?\s+IS\s+NOT\s+NULL$`)

// LabelWords says in plain words which records a goal's own label counts.
func LabelWords(o Outcome) string {
	if o.Spec == nil {
		return "the records that meet the goal"
	}
	noun := "rows"
	if o.Spec.Key != "" {
		noun = "orders"
	}
	cond := strings.TrimSpace(o.Spec.Condition)
	if m := notNull.FindStringSubmatch(cond); len(m) == 2 {
		return fmt.Sprintf("%s with any row in %s (%s is set)", noun, o.Spec.Table, m[1])
	}
	return fmt.Sprintf("%s with a row in %s where %s", noun, o.Spec.Table, cond)
}

// GoalOutcomes lists the goals' own outcomes the brain can learn, for its plan.
func GoalOutcomes(goals []Goal) []brain.Outcome {
	var out []brain.Outcome
	for n := range goals {
		g := &goals[n]
		o := g.Outcome
		if o.Spec == nil || o.State != OutcomeLearnable && o.State != OutcomeLearned {
			continue
		}
		spec := *o.Spec
		out = append(out, brain.Outcome{Name: o.Name, Label: o.Label, Entity: brain.EntityOrder, Noun: "goal results", Custom: &spec})
	}
	return out
}
