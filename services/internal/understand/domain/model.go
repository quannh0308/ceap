package domain

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/playbook"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
)

const (
	ModelReserveUSD = 0.03
	maxMeaningChars = 160
	maxWhyChars     = 300
)

// Model is one Converse call at temperature 0: a system text and a user text in, the reply text and its cost out.
type Model interface {
	Converse(ctx context.Context, system, user string) (text string, costUSD float64, err error)
}

// Budget is the cost check of the brief: a run reserves under the writeup kind and settles what it spent.
type Budget interface {
	Reserve(ctx context.Context, unit, kind string, usd float64) (string, error)
	Settle(ctx context.Context, id string, usd float64) error
}

// Reply is what the model returns: one domain of the list or other, the columns it read it from and why.
type Reply struct {
	Domain  string   `json:"domain"`
	Columns []string `json:"columns"`
	Why     string   `json:"why"`
}

const system = `You name what a dataset is in the world. Pick exactly one domain id from the list, or "other" when none fits.
Read only the column meanings, the plan fields and the names given. Never guess a business the meanings do not show.
Read the main table first: the family is what its main table records; the other tables only add to it.
Answer with one JSON object and nothing else: {"domain": "<id or other>", "columns": ["<column>", ...], "why": "<one sentence>"}.
The columns are the main table's plan columns that show the domain.`

var jsonObject = regexp.MustCompile(`(?s)\{.*\}`)

func (p *Picker) ask(ctx context.Context, in *Input) (Reply, float64, error) {
	if p.Model == nil {
		return Reply{}, 0, fmt.Errorf("the domain step needs a model for %s", in.Family)
	}
	res := ""
	if p.Budget != nil {
		var err error
		if res, err = p.Budget.Reserve(ctx, p.Unit, org.KindWriteup, ModelReserveUSD); err != nil {
			return Reply{}, 0, fmt.Errorf("reserve the domain step: %w", err)
		}
	}
	text, cost, err := p.Model.Converse(ctx, system, Prompt(in))
	if p.Budget != nil {
		if serr := p.Budget.Settle(ctx, res, cost); serr != nil && err == nil {
			err = serr
		}
	}
	if err != nil {
		return Reply{}, cost, fmt.Errorf("pick the domain of %s: %w", in.Family, err)
	}
	r, err := ParseReply(text)
	return r, cost, err
}

// ParseReply reads the model's JSON reply, allowing text around one JSON object.
func ParseReply(text string) (Reply, error) {
	var r Reply
	raw := jsonObject.FindString(text)
	if raw == "" {
		return r, fmt.Errorf("the domain reply holds no JSON object")
	}
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		return r, fmt.Errorf("read the domain reply: %w", err)
	}
	r.Domain = strings.TrimSpace(r.Domain)
	if len(r.Why) > maxWhyChars {
		r.Why = r.Why[:maxWhyChars]
	}
	return r, nil
}

// Prompt is the user text: the closed list with each domain's line, then what the family shows. It holds no rows,
// keys or personal values; lookup names are public place names.
func Prompt(in *Input) string {
	var b strings.Builder
	b.WriteString("Domains:\n")
	all, _ := playbook.Domains()
	for i := range all {
		fmt.Fprintf(&b, "- %s: %s\n", all[i].ID, all[i].Describe)
	}
	b.WriteString("- other: none of these.\n\n")
	if in.Main != "" {
		fmt.Fprintf(&b, "Main table: %s\n\n", in.Main)
	}
	b.WriteString("Plans:\n")
	for i := range in.Plans {
		p := &in.Plans[i]
		fmt.Fprintf(&b, "- %s, shape %s, fields %s\n", p.Dataset, p.Shape, planFields(p))
	}
	b.WriteString("\nColumn meanings:\n")
	for _, c := range mainFirst(slices.Sorted(maps.Keys(in.Meanings)), in.Main) {
		fmt.Fprintf(&b, "- %s: %s\n", c, clip(in.Meanings[c], maxMeaningChars))
	}
	if in.StoryLine != "" {
		fmt.Fprintf(&b, "\nStory: %s\n", in.StoryLine)
	}
	for _, l := range in.Lookups {
		fmt.Fprintf(&b, "\nOutside table %s, %s: %s\n", l.Dataset, l.Column, strings.Join(l.Values[:min(len(l.Values), maxLookupValues)], ", "))
	}
	if in.Pack != "" {
		fmt.Fprintf(&b, "\nPack: %s\n", in.Pack)
	}
	return b.String()
}

// mainFirst puts the main table's columns, keyed as table.column, before the other tables' columns.
func mainFirst(keys []string, main string) []string {
	if main == "" {
		return keys
	}
	slices.SortStableFunc(keys, func(a, b string) int {
		return boolOrder(!strings.HasPrefix(a, main+".")) - boolOrder(!strings.HasPrefix(b, main+"."))
	})
	return keys
}

func boolOrder(b bool) int {
	if b {
		return 1
	}
	return 0
}

func planFields(p *cube.Plan) string {
	var parts []string
	for _, f := range []string{"Time", "End", "Place", "Type", "Amount", "Distance", "Level", "Source", "Template", "Tenure", "Outcome", "Card"} {
		if cols := FieldColumns(p, []string{f}); len(cols) == 1 {
			parts = append(parts, f+"="+cols[0])
		}
	}
	return strings.Join(parts, ", ")
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
