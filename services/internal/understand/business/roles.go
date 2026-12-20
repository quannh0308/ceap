package business

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strings"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/llm"
	"github.com/quannh0308/ceap/services/internal/understand/packs"
)

const (
	ConfidentRole = 0.8
	EmbeddedRole  = 0.6
	ModelRole     = 0.6
	MinSimilarity = 0.25
	MinMargin     = 0.1

	PackRoleConfidence = 0.85
)

var roleTexts = map[string]string{
	"text":     "free text comment, description or message written by people",
	"amount":   "money amount, price, total paid",
	"time":     "date and time of an event",
	"category": "category, type, class or group label",
	"person":   "customer, user or person id",
	"item":     "product, item or stock code",
	"score":    "rating or score in stars",
	"status":   "status or state of an order",
	"flag":     "yes or no flag, fraud marker",
}

// RoleTag is the role CEAP gives a column, with how sure it is and which step decided.
type RoleTag struct {
	Dataset    string
	Column     string
	Role       string
	Confidence float64
	Source     string
	Pack       string `json:",omitempty"`
	PackRole   string `json:",omitempty"`
	Reason     string `json:",omitempty"`
}

type VectorCache interface {
	GetVector(ctx context.Context, key string) ([]float32, bool, error)
	PutVector(ctx context.Context, key string, v []float32) error
}

// RoleTagger tags column roles: rules first, cached Titan embeddings next, the language model last.
type RoleTagger struct {
	Embed    Embedder
	Converse llm.Converser
	Model    string
	Cache    VectorCache
}

var (
	// codeSuffix names a code column, such as payment_type: its numbers are categories, never a score or an amount.
	codeSuffix = regexp.MustCompile(`(type|code|kind|class)$`)
	// countName names a count of things, such as passenger_count: a number, but no money amount.
	countName = regexp.MustCompile(`(count|passengers)$`)
)

func ruleRole(t Table, c dataset.ColumnProfile) (role string, confidence float64) {
	n := plain(c.Name)
	switch {
	case isKey(t, c.Name):
		return "key", 1
	case IsTime(c):
		return "time", 0.95
	case codeSuffix.MatchString(n) && c.DistinctCount <= 50:
		return "category", 0.85
	case countName.MatchString(n):
		return "other", 0.85
	case IsScore(c) && scoreName.MatchString(n):
		return "score", 0.9
	case personName.MatchString(n):
		return "person", 0.85
	case itemName.MatchString(n):
		return "item", 0.85
	case statusName.MatchString(n) && c.DistinctCount >= 2 && c.DistinctCount <= 30:
		return "status", 0.85
	case strings.HasSuffix(n, "type") && c.DistinctCount <= 50:
		return "category", 0.7
	case amountName.MatchString(n) && c.Type != "string":
		return "amount", 0.9
	case c.DistinctCount == 2:
		return "flag", 0.7
	case c.Type == "string" && c.DistinctCount <= 50:
		return "category", 0.7
	}
	return "other", 0.3
}

// ReviseRoles fixes stored tags the current rules read otherwise, so a code column tagged a score, a count tagged an
// amount, or a money column such as a surcharge tagged a score reads right without mining again. Pack tags stay.
func ReviseRoles(tags []RoleTag) []RoleTag {
	out := slices.Clone(tags)
	for i := range out {
		t := &out[i]
		n := plain(t.Column)
		if t.Source == "pack" || (t.Role != "score" && t.Role != "amount") {
			continue
		}
		switch {
		case codeSuffix.MatchString(n):
			t.Role, t.Confidence, t.Source = "category", 0.85, "rules"
		case countName.MatchString(n):
			t.Role, t.Confidence, t.Source = "other", 0.85, "rules"
		case t.Role == "score" && amountName.MatchString(n) && !scoreName.MatchString(n):
			t.Role, t.Confidence, t.Source = "amount", 0.9, "rules"
		}
	}
	return out
}

func RuleRoles(t Table, active ...packs.Pack) []RoleTag {
	out := make([]RoleTag, 0, len(t.Columns))
	for ic := range t.Columns {
		c := t.Columns[ic]
		if tag, ok := packRole(t, c, active); ok {
			out = append(out, tag)
			continue
		}
		role, conf := ruleRole(t, c)
		out = append(out, RoleTag{Dataset: t.Dataset, Column: c.Name, Role: role, Confidence: conf, Source: "rules"})
	}
	return out
}

func packRole(t Table, c dataset.ColumnProfile, active []packs.Pack) (RoleTag, bool) {
	tag, ok := MatchPackRole(t, c, active)
	if ok && isKey(t, c.Name) && tag.Role != "time" {
		return RoleTag{}, false
	}
	return tag, ok
}

// PackRoles tags every column a domain pack role names, key columns included, for the outcome templates.
func PackRoles(t Table, active []packs.Pack) []RoleTag {
	var out []RoleTag
	for ic := range t.Columns {
		if tag, ok := MatchPackRole(t, t.Columns[ic], active); ok {
			out = append(out, tag)
		}
	}
	return out
}

func MatchPackRole(t Table, c dataset.ColumnProfile, active []packs.Pack) (RoleTag, bool) {
	name := packs.Plain(strings.TrimSuffix(c.Name, dataset.HashSuffix))
	for ip := range active {
		p := &active[ip]
		if !p.Domain() {
			continue
		}
		for ir := range p.Roles {
			if r := &p.Roles[ir]; r.Matches(name) {
				reason := fmt.Sprintf("the column name matches the %s pack role %s", p.Name, r.Name)
				return RoleTag{Dataset: t.Dataset, Column: c.Name, Role: packs.ReadKind(r.Kind), Confidence: PackRoleConfidence, Source: "pack",
					Pack: p.ID(), PackRole: r.Name, Reason: reason}, true
			}
		}
	}
	return matchOwnKey(t, c, active)
}

// matchOwnKey gives a table's own key column the entity role its table name names, such as pk of fin_loan as the loan.
func matchOwnKey(t Table, c dataset.ColumnProfile, active []packs.Pack) (RoleTag, bool) {
	if !slices.Contains(t.Key, c.Name) && c.Name != "pk" {
		return RoleTag{}, false
	}
	table := packs.Plain(t.Dataset)
	for ip := range active {
		p := &active[ip]
		for ir := range p.Roles {
			r := &p.Roles[ir]
			if p.Domain() && (r.Kind == "entity" || r.Kind == "person") && strings.HasSuffix(table, packs.Plain(r.Name)) {
				reason := fmt.Sprintf("the table's own key and its name match the %s pack role %s", p.Name, r.Name)
				return RoleTag{Dataset: t.Dataset, Column: c.Name, Role: packs.ReadKind(r.Kind), Confidence: PackRoleConfidence, Source: "pack",
					Pack: p.ID(), PackRole: r.Name, Reason: reason}, true
			}
		}
	}
	return RoleTag{}, false
}

func FlagColumns(g Group) []string {
	var out []string
	for _, t := range g.Tables {
		for _, tag := range RuleRoles(t, g.Packs...) {
			if tag.Role == "flag" && tag.Pack != "" {
				out = append(out, tag.Column)
			}
		}
	}
	return out
}

func describeForRole(c dataset.ColumnProfile) string {
	text := fmt.Sprintf("Column %s, type %s, %d distinct values", words(c.Name), c.Type, c.DistinctCount)
	if c.Masked {
		return text
	}
	for i, v := range c.TopValues {
		if i == 3 {
			break
		}
		text += ", " + clip(v.Value)
	}
	return text
}

func (rt RoleTagger) vector(ctx context.Context, text string) ([]float32, error) {
	sum := sha256.Sum256([]byte(EmbeddingModel + "\n" + text))
	key := hex.EncodeToString(sum[:8])
	if v, ok, err := rt.Cache.GetVector(ctx, key); err != nil || ok {
		return v, err
	}
	v, err := rt.Embed.Embed(ctx, text)
	if err != nil {
		return nil, fmt.Errorf("embed column: %w", err)
	}
	return v, rt.Cache.PutVector(ctx, key, v)
}

func (rt RoleTagger) prototypes(ctx context.Context) (map[string][]float32, error) {
	out := map[string][]float32{}
	for role, text := range roleTexts {
		v, err := rt.vector(ctx, text)
		if err != nil {
			return nil, err
		}
		out[role] = v
	}
	return out, nil
}

func nearestRole(v []float32, protos map[string][]float32) (role string, confidence float64) {
	best, second := 0.0, 0.0
	for _, r := range slices.Sorted(maps.Keys(protos)) {
		s := cosine(v, protos[r])
		if s > best {
			role, best, second = r, s, best
		} else if s > second {
			second = s
		}
	}
	if best < MinSimilarity || best-second < MinMargin {
		return "", 0
	}
	return role, math.Min(EmbeddedRole+best-second, ConfidentRole-0.01)
}

func (rt RoleTagger) embedRoles(ctx context.Context, g Group, tags []RoleTag) error {
	protos, err := rt.prototypes(ctx)
	if err != nil {
		return err
	}
	for i := range tags {
		if tags[i].Confidence >= ConfidentRole {
			continue
		}
		c, _ := g.Table(tags[i].Dataset).Column(tags[i].Column)
		v, err := rt.vector(ctx, describeForRole(c))
		if err != nil {
			return err
		}
		if role, conf := nearestRole(v, protos); role != "" && conf > tags[i].Confidence {
			tags[i].Role, tags[i].Confidence, tags[i].Source = role, math.Round(conf*100)/100, "embedding"
		}
	}
	return nil
}

func buildRolePrompt(g Group, low []int, tags []RoleTag) string {
	var lines []string
	for _, i := range low {
		c, _ := g.Table(tags[i].Dataset).Column(tags[i].Column)
		lines = append(lines, "- "+tags[i].Column+": "+describeForRole(c))
	}
	return "Give each column of a business dataset one role from this list: " + strings.Join(slices.Sorted(maps.Keys(kindTexts(g))), ", ") +
		", other. Answer with JSON only, column name to role.\n" + describePacks(g) + strings.Join(lines, "\n")
}

func kindTexts(g Group) map[string]string {
	if !slices.ContainsFunc(g.Packs, packs.Pack.Domain) {
		return roleTexts
	}
	out := maps.Clone(roleTexts)
	out["entity"] = "id of a thing the table describes, such as an account, a card or a loan"
	return out
}

func describePacks(g Group) string {
	var b strings.Builder
	for ip := range g.Packs {
		p := &g.Packs[ip]
		if !p.Domain() {
			continue
		}
		b.WriteString("The data is " + strings.ToLower(strings.TrimSuffix(p.Summary, ".")) + ". Its column meanings:\n")
		for ir := range p.Roles {
			b.WriteString("- " + p.Roles[ir].Name + " (" + p.Roles[ir].Kind + "): " + p.Roles[ir].Describe + "\n")
		}
	}
	return b.String()
}

func (rt RoleTagger) askRoles(ctx context.Context, g Group, tags []RoleTag) error {
	var low []int
	for i := range tags {
		if tags[i].Confidence < EmbeddedRole {
			low = append(low, i)
		}
	}
	if len(low) == 0 || rt.Converse == nil {
		return nil
	}
	kinds := kindTexts(g)
	reply, err := Worder{Converse: rt.Converse, Model: rt.Model}.askModel(ctx, buildRolePrompt(g, low, tags))
	if err != nil {
		return err
	}
	var roles map[string]string
	start, end := strings.Index(reply, "{"), strings.LastIndex(reply, "}")
	if start < 0 || end <= start || json.Unmarshal([]byte(reply[start:end+1]), &roles) != nil {
		return nil
	}
	for _, i := range low {
		if role := roles[tags[i].Column]; kinds[role] != "" {
			tags[i].Role, tags[i].Confidence, tags[i].Source = role, ModelRole, "llm"
		}
	}
	return nil
}

func (rt RoleTagger) TagRoles(ctx context.Context, g Group) ([]RoleTag, error) {
	var tags []RoleTag
	for _, t := range g.Tables {
		tags = append(tags, RuleRoles(t, g.Packs...)...)
	}
	if rt.Embed == nil || rt.Cache == nil {
		return tags, nil
	}
	if err := rt.embedRoles(ctx, g, tags); err != nil {
		return tags, fmt.Errorf("tag roles of %s: %w", g.Main, err)
	}
	if err := rt.askRoles(ctx, g, tags); err != nil {
		return tags, fmt.Errorf("tag roles of %s: %w", g.Main, err)
	}
	return tags, nil
}
