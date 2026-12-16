package brief

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime/types"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/llm"
	"github.com/quannh0308/ceap/services/internal/understand/brain"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

const (
	Model      = "amazon.nova-pro-v1:0"
	MaxClaims  = 12
	maxTokens  = 1500
	maxText    = 200
	maxHorizon = 365
)

var (
	ErrBadBrief  = errors.New("brief is not valid")
	SettingNames = []string{"cadence", "budget", "cooldown", "holdout", "channel", "filter"}
	Acts         = []string{"review", "photo", "question", "win_back", "data_request", "watch"}
	spaces       = regexp.MustCompile(`\s+`)
	outcomeWords = map[string]*regexp.Regexp{
		brain.LowScore:   regexp.MustCompile(`bad|low|negative|poor|1 or 2|one or two`),
		brain.ReviewText: regexp.MustCompile(`review`),
		brain.Repurchase: regexp.MustCompile(`repeat|again|return|loyal|repurchas|come back`),
	}
)

// Reader asks the stage model for the claims of a brief.
type Reader struct {
	Converse llm.Converser
	Model    string
}

// ReadClaims asks the stage model for the brief's claims and keeps only those that pass ValidateClaims.
func (r Reader) ReadClaims(ctx context.Context, text string, f home.Family) ([]Claim, error) {
	out, err := r.Converse.Converse(ctx, &bedrockruntime.ConverseInput{
		ModelId:         aws.String(r.Model),
		Messages:        []types.Message{{Role: types.ConversationRoleUser, Content: []types.ContentBlock{&types.ContentBlockMemberText{Value: BuildPrompt(text, f)}}}},
		InferenceConfig: &types.InferenceConfiguration{MaxTokens: aws.Int32(maxTokens), Temperature: aws.Float32(0)},
	})
	if err != nil {
		return nil, fmt.Errorf("read brief of %s with %s: %w", f.ID, r.Model, err)
	}
	return ValidateClaims(text, f, ParseClaims(replyText(out))), nil
}

func replyText(out *bedrockruntime.ConverseOutput) string {
	msg, ok := out.Output.(*types.ConverseOutputMemberMessage)
	if !ok || len(msg.Value.Content) == 0 {
		return ""
	}
	text, _ := msg.Value.Content[0].(*types.ContentBlockMemberText)
	if text == nil {
		return ""
	}
	return text.Value
}

// BuildPrompt gives the stage model the brief, the family schema with roles and the claim shapes it may return.
func BuildPrompt(text string, f home.Family) string {
	var schema []string
	for _, m := range f.Members {
		cols := make([]string, 0, len(m.Columns))
		for k := range m.Columns {
			c := &m.Columns[k]
			cols = append(cols, c.Name+" ("+c.Type+roleNote(f, m.Dataset, c.Name)+")")
		}
		schema = append(schema, fmt.Sprintf("Table %s: %s", m.Dataset, strings.Join(cols, ", ")))
	}
	return "A person wrote a brief about a business dataset. Split it into claims. Use only tables and columns of the schema, " +
		"and copy for each claim the exact sentence of the brief it came from.\n" +
		"Kinds:\n" +
		"- definition with template identity: a column identifies one thing; table, column, and against = the column that really names that thing, or empty when it means one row.\n" +
		"- definition with template rule: a condition that holds on every row; table, scope (SQL condition, may be empty), condition (SQL condition).\n" +
		"- definition with template none: anything else.\n" +
		"- goal: what the person wants more or less of; text, outcome = one of " + strings.Join(builtInOutcomes(), ", ") +
		" when it fits, else table and condition (SQL condition on columns of that one table that marks a success row; put any time window in horizon_days, not in the condition); act = one of " + strings.Join(Acts, ", ") + ".\n" +
		"- limit: setting = one of " + strings.Join(SettingNames, ", ") + ", value (for cadence: daily or weekly).\n" +
		"A goal without a fitting outcome must have table and condition, for example " +
		`{"kind": "goal", "text": "more large orders", "table": "orders", "condition": "\"total\" > 100", "horizon_days": 30}` + ".\n" +
		"SQL conditions use double-quoted column names of one table, comparisons, and, or, not, in, like, is null, coalesce, length, lower, trim; " +
		"never a subquery, EXISTS, a join, another table or a date function.\n" +
		`Answer with JSON only: {"claims": [{"kind": "...", "text": "...", "sentence": "...", "template": "...", "table": "...", "column": "...", "against": "...", ` +
		`"scope": "...", "condition": "...", "outcome": "...", "horizon_days": 0, "act": "...", "setting": "...", "value": "..."}]}` +
		"\n\nSchema:\n" + strings.Join(schema, "\n") + "\n\nBrief:\n" + text
}

func roleNote(f home.Family, table, column string) string {
	for _, t := range f.Tags {
		if t.Dataset == table && t.Column == column && t.Role != "" {
			return ", role " + t.Role
		}
	}
	return ""
}

func builtInOutcomes() []string {
	return []string{brain.LowScore, brain.ReviewText, brain.Repurchase}
}

type wireClaim struct {
	Kind        string `json:"kind"`
	Text        string `json:"text"`
	Sentence    string `json:"sentence"`
	Template    string `json:"template"`
	Table       string `json:"table"`
	Column      string `json:"column"`
	Against     string `json:"against"`
	Scope       string `json:"scope"`
	Condition   string `json:"condition"`
	Outcome     string `json:"outcome"`
	HorizonDays int    `json:"horizon_days"`
	Act         string `json:"act"`
	Setting     string `json:"setting"`
	Value       any    `json:"value"`
}

// ParseClaims reads the model's JSON reply; a reply it cannot read gives no claims.
func ParseClaims(reply string) []Claim {
	start, end := strings.Index(reply, "{"), strings.LastIndex(reply, "}")
	if start < 0 || end <= start {
		return nil
	}
	var w struct {
		Claims []wireClaim `json:"claims"`
	}
	if json.Unmarshal([]byte(reply[start:end+1]), &w) != nil {
		return nil
	}
	out := make([]Claim, 0, len(w.Claims))
	for n := range w.Claims {
		c := &w.Claims[n]
		out = append(out, Claim{Kind: firstWord(c.Kind), Text: llm.CleanText(c.Text, maxText), Sentence: strings.TrimSpace(c.Sentence), Template: c.Template,
			Table: c.Table, Column: strings.Trim(c.Column, `"`), Against: strings.Trim(c.Against, `"`), Scope: c.Scope, Condition: c.Condition,
			Outcome: c.Outcome, HorizonDays: c.HorizonDays, Act: c.Act, Setting: c.Setting, Value: fmt.Sprint(orEmpty(c.Value))})
	}
	return out
}

func firstWord(s string) string {
	if f := strings.Fields(strings.ToLower(s)); len(f) > 0 {
		return f[0]
	}
	return ""
}

func orEmpty(v any) any {
	if v == nil {
		return ""
	}
	return v
}

// ValidateClaims drops claims whose sentence is not in the brief or that name a table or column the family lacks.
func ValidateClaims(text string, f home.Family, claims []Claim) []Claim {
	brief := normalize(text)
	var out []Claim
	for n := range claims {
		c := &claims[n]
		if len(out) == MaxClaims {
			break
		}
		if c.Sentence == "" || !strings.Contains(brief, normalize(c.Sentence)) {
			continue
		}
		if fixed, ok := checkShape(f, *c); ok {
			fixed.ID = fmt.Sprintf("c%d", len(out)+1)
			out = append(out, fixed)
		}
	}
	return out
}

func checkShape(f home.Family, c Claim) (Claim, bool) {
	if c.Text == "" {
		c.Text = llm.CleanText(c.Sentence, maxText)
	}
	if c.Table != "" && f.Table(c.Table).Dataset == "" {
		return Claim{}, false
	}
	if slices.ContainsFunc(c.Columns(), func(col string) bool { return !hasColumn(f, c.Table, col) }) {
		return Claim{}, false
	}
	switch c.Kind {
	case KindDefinition:
		return shapeDefinition(f, c)
	case KindGoal:
		c.Condition, c.Text = unqualify(f, c.Condition), plainGoal(c.Text)
		if c.Table == "" && c.Condition != "" {
			c.Table = inferTable(f, c.Condition)
		}
		return shapeGoal(c), true
	case KindLimit:
		if !slices.Contains(SettingNames, c.Setting) {
			c.Setting = TemplateNone
		}
		c.Template = TemplateSetting
		return c, true
	}
	return Claim{}, false
}

func shapeDefinition(f home.Family, c Claim) (Claim, bool) {
	switch c.Template {
	case TemplateIdentity:
		if c.Table == "" || c.Column == "" {
			return Claim{}, false
		}
		c = pointAtPerson(f, c)
	case TemplateRule:
		c.Condition, c.Scope = unqualify(f, c.Condition), unqualify(f, c.Scope)
		if c.Table == "" || c.Condition == "" {
			return Claim{}, false
		}
	default:
		c.Template = TemplateNone
	}
	return c, true
}

func shapeGoal(c Claim) Claim {
	c.Template = TemplateOutcome
	words := strings.ToLower(c.Text + " " + c.Sentence)
	if slices.Contains(builtInOutcomes(), c.Outcome) && !outcomeWords[c.Outcome].MatchString(words) {
		c.Outcome = fittingOutcome(words)
	}
	if !slices.Contains(builtInOutcomes(), c.Outcome) {
		c.Outcome = ""
	}
	if !slices.Contains(Acts, c.Act) {
		c.Act = ""
	}
	c.HorizonDays = min(max(c.HorizonDays, 0), maxHorizon)
	return c
}

func fittingOutcome(words string) string {
	var fit []string
	for _, name := range builtInOutcomes() {
		if outcomeWords[name].MatchString(words) {
			fit = append(fit, name)
		}
	}
	if len(fit) != 1 {
		return ""
	}
	return fit[0]
}

func pointAtPerson(f home.Family, c Claim) Claim {
	if c.Against == c.Column {
		c.Against = ""
	}
	s := f.Shop
	buyer := c.Column == s.Buyer || c.Column == s.PeopleKey
	if c.Against != "" || s.People == "" || s.Person == "" || s.Person == c.Column || !buyer || !hasColumn(f, s.People, c.Column) {
		return c
	}
	c.Table, c.Against = s.People, s.Person
	return c
}

func hasColumn(f home.Family, table, column string) bool {
	if table == "" {
		return false
	}
	return slices.ContainsFunc(f.Table(table).Columns, func(c dataset.ColumnProfile) bool { return strings.EqualFold(c.Name, column) })
}

func inferTable(f home.Family, condition string) string {
	best, count, tied := "", 0, false
	for _, m := range f.Members {
		n := len(conditionColumns(f, m.Dataset, condition))
		switch {
		case n > count:
			best, count, tied = m.Dataset, n, false
		case n == count && n > 0:
			tied = true
		}
	}
	if tied {
		return ""
	}
	return best
}

var (
	wantPrefix  = regexp.MustCompile(`(?i)^(we|i)\s+(want|would like|need)\s+(to\s+)?`)
	goalTrailer = regexp.MustCompile(`(?i)(:|,?\s+meaning\s|,?\s+that is\s|,?\s+i\.e\.\s).*$`)
)

func plainGoal(text string) string {
	head := goalTrailer.ReplaceAllString(wantPrefix.ReplaceAllString(strings.TrimSpace(text), ""), "")
	return strings.TrimRight(strings.TrimSpace(head), ".")
}

func unqualify(f home.Family, condition string) string {
	for _, m := range f.Members {
		condition = strings.ReplaceAll(condition, m.Dataset+".", "")
	}
	return condition
}

func normalize(s string) string {
	return strings.ToLower(spaces.ReplaceAllString(strings.TrimSpace(strings.Trim(s, `"`)), " "))
}
