package analyst

import (
	"context"
	"encoding/json"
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

// Proposal is the analyst's accepted ideas, the model that wrote them and what the calls cost.
type Proposal struct {
	Ideas   []Idea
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
		if perr == nil {
			p.Ideas = ideas
			return p, nil
		}
		if p.Calls > MaxRepairs {
			return p, fmt.Errorf("the analyst's reply broke the schema after %d repairs: %w", MaxRepairs, perr)
		}
		p.ModelID = a.RepairID
		if text, err = a.call(ctx, unit, a.Repair, repairText(string(body), text, perr), &p); err != nil {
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

You never compute a verdict. Code runs every check on data you have not seen: after the brief's cut date "cut", or
at a finer grain than the brief's month and year cells (a place, an hour, a day type). An idea that only repeats a
number in "alreadyShown" counts for nothing. Prefer ideas a person can act on.

Each check holds "expect" ("up" or "down") and exactly one of:
- "plan": a query plan on a table in "tables": {"table", "grain", "measures": [{"name", "measure"}],
  "groups": [<exactly one time key>], "filters": [{"column", "op", "value"}], "limit": 10}.
  "measure" is copied from the table's "measures" list exactly (for example "rows", "mean:fare_amount",
  "share:outcome/rows"); the first measure is the one code judges. "grain" is one of the table's "grains" and its
  "keys" must hold every column you filter or group on ("year" counts as held by a grain with month or day). "groups" holds one time key: "year", "month" or "day". Code reads the first and
  the last time group, so filter to the span you mean (op one of =, !=, in, <, <=, >, >=, between; a day filter
  value is "YYYY-MM-DD"). Every plan filters on something the brief does not hold: a day on or after "cut", or a
  place, hour, day type or other column. Kinds "compare", "trend" and "share" use plans. Add "against": "city" to
  a plan that filters one place, to compare its change with the change of all places.
- "finder": {"finder", "dataset", "measure"?, "filters"?}. Kind "forecast" reads finder "forecast" (filters on
  series, band, peak), "group" reads "segments" (filter group_id, measure a centre number), "flag" reads
  "anomalies" (filter entity_kind), "contribution" reads "changes" (filters on dimension and value).
- "curated": the name of a curated answer. Kind "curated" only.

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
