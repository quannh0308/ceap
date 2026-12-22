package analyst

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/quannh0308/ceap/services/internal/understand/askceap"
)

const (
	MaxRepairs = 2
	// ModelCheckUSD is what the AI cost check reserves before each model call.
	ModelCheckUSD = 0.60
)

// Analyst proposes ideas: one call to Main, then up to MaxRepairs calls to Repair when the reply breaks the schema.
type Analyst struct {
	Main     askceap.Model
	Repair   askceap.Model
	MainID   string
	RepairID string
	Budget   askceap.Budget
}

// Proposal is the analyst's accepted ideas, the model that wrote them and what the calls cost. Refused are the ideas
// that still read what the brief does not offer after the repairs; they are never checked or counted as tested.
type Proposal struct {
	Ideas   []Idea
	Refused []Refused
	ModelID string
	CostUSD float64
	Calls   int
}

// Propose sends the brief and returns ideas that keep the schema, or an error after the repairs fail.
func (a *Analyst) Propose(ctx context.Context, unit string, b *Brief) (Proposal, error) {
	body, err := json.Marshal(b)
	if err != nil {
		return Proposal{}, fmt.Errorf("write the brief: %w", err)
	}
	p := Proposal{ModelID: a.MainID}
	text, err := a.call(ctx, unit, a.Main, string(body), &p)
	if err != nil {
		return p, err
	}
	for {
		ideas, perr := ParseIdeas(text)
		var refused []Refused
		if perr == nil {
			nameLabels(ideas)
			ideas, refused = b.fitIdeas(ideas)
		}
		if perr == nil && (len(refused) == 0 || p.Calls > MaxRepairs) {
			p.Ideas, p.Refused = ideas, refused
			return p, nil
		}
		if p.Calls > MaxRepairs {
			return p, fmt.Errorf("the analyst's reply broke the schema after %d repairs: %w", MaxRepairs, perr)
		}
		why := perr
		if why == nil {
			why = errors.New(refusedText(refused))
		}
		p.ModelID = a.RepairID
		if text, err = a.call(ctx, unit, a.Repair, repairText(string(body), text, why), &p); err != nil {
			return p, err
		}
	}
}

func (a *Analyst) call(ctx context.Context, unit string, m askceap.Model, user string, p *Proposal) (string, error) {
	if err := a.Budget.CheckAI(ctx, unit, ModelCheckUSD); err != nil {
		return "", fmt.Errorf("check the AI cost: %w", err)
	}
	text, cost, err := m.Converse(ctx, System, user)
	p.Calls++
	p.CostUSD += cost
	if err != nil {
		return "", fmt.Errorf("ask the analyst: %w", err)
	}
	return text, a.Budget.SpendAI(ctx, unit, cost)
}

func repairText(brief, previous string, err error) string {
	return fmt.Sprintf("Brief:\n%s\n\nYour last reply:\n%s\n\nIt broke the schema: %s\nReply again with ONE JSON object that keeps the schema.", brief, previous, err)
}

// System is the analyst's instruction. It asks for typed checks only; code runs them and sets every verdict.
const System = `You are a data analyst. You read a brief about one dataset version, built by code, and propose up to 12
ideas that explain the data. Reply with ONE JSON object and nothing else:
{"hypotheses": [{"claim": "...", "kind": "...", "checks": [ ... ]}]}

You never compute a verdict. Code runs every check on data you have not seen: the months from the brief's cut date
"cut" to the last month of the data, or a finer key than the brief's month and year cells (a place, an hour, a day
type). So propose what you expect to happen FROM THE CUT ON: a trend in the cells you expect to go on, or a part of
the data (a place, an hour, a day type, a payment) you expect to move differently from the rest. An idea that only
repeats a number in "alreadyShown" counts for nothing. Code holds an idea only when its change beats the noise of
the months before the cut, so prefer parts that move a lot against the rest (a place with "against": "city", night
against day, weekend against weekday) over small drifts. Prefer ideas a person can act on.

Each check holds "expect" ("up" or "down") and exactly one of:
- "plan": a query plan on a table in "tables": {"table", "grain", "measures": [{"name", "measure"}],
  "groups": ["month"], "filters": [{"column", "op", "value"}], "limit": 100}.
  "measure" is copied from the table's "measures" list exactly (for example "rows", "mean:fare_amount",
  "share:card/rows"); the first measure is the one code judges. "grain" is one of the table's "grains" and its
  "keys" must hold every column you filter or group on. "groups" holds exactly one time key: "month" when the grain
  keeps month, else "day". Never group by an hour, a place or a day type: filter on it instead, and write a second
  plan for the other side when you compare. Do not filter on month, day or year: code reads the plan from the cut
  to the last month and judges the change from the first to the last month there (op one of =, !=, in, <, <=, >,
  >=, between). Kinds "compare", "trend" and "share" use plans. Add "against": "city" to a plan that filters one
  place, to compare its change with the change of all places.
- "finder": {"finder", "dataset", "measure"?, "filters"?}, only for "forecast" or a finder whose output the
  brief holds ("groups", "flags" or "changes"); "flag" ideas only when the data has a label in "roles". Kind "forecast" reads finder "forecast" (filters on
  series, band, peak), "group" reads "segments" (filter group_id, measure a centre number), "flag" reads
  "anomalies" (filter entity_kind), "contribution" reads "changes" (filters on dimension and value).
- "curated": the "name" of a curated answer from the brief's "curated" list; its "reads" says what number goes up
  or down. Kind "curated" only; never when the list is empty.

Kinds and expect:
- trend/share: the first measure from the first to the last time group rises (up) or falls (down).
- compare: two plans over the same time span, or one plan with "against": "city". It holds when the first plan's
  change is larger (up) or smaller (down) than the second plan's change. Code never compares two levels at one
  time, so say "rose faster" or "fell more", not "is higher".
- forecast: the forecast is above (up) or below (down) the same week last time.
- group: the group's centre number is above (up) or below (down) the other groups.
- flag: flagged entities hold the label more (up) or less (down) often than all entities.
- contribution: the part moved the total change up or down.

Rules: no numbers you did not read in the brief, no causes (never "because", "drives", "leads to"), one idea per
claim, at most 2 checks per idea, never a single person, card or customer.`
