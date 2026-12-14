package business

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"

	"github.com/quannh0308/ceap/services/internal/dataset"
	"github.com/quannh0308/ceap/services/internal/llm"
)

const (
	ConfidentRole = 0.8
	EmbeddedRole  = 0.6
	ModelRole     = 0.6
	MinSimilarity = 0.25
	MinMargin     = 0.1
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

func ruleRole(t Table, c dataset.ColumnProfile) (role string, confidence float64) {
	n := plain(c.Name)
	switch {
	case isKey(t, c.Name):
		return "key", 1
	case isTime(c):
		return "time", 0.95
	case isScore(c):
		return "score", 0.9
	case personName.MatchString(n):
		return "person", 0.85
	case itemName.MatchString(n):
		return "item", 0.85
	case statusName.MatchString(n) && c.DistinctCount >= 2 && c.DistinctCount <= 30:
		return "status", 0.85
	case amountName.MatchString(n) && c.Type != "string":
		return "amount", 0.9
	case c.DistinctCount == 2:
		return "flag", 0.7
	case c.Type == "string" && c.DistinctCount <= 50:
		return "category", 0.7
	}
	return "other", 0.3
}

func RuleRoles(t Table) []RoleTag {
	out := make([]RoleTag, 0, len(t.Columns))
	for ic := range t.Columns {
		role, conf := ruleRole(t, t.Columns[ic])
		out = append(out, RoleTag{Dataset: t.Dataset, Column: t.Columns[ic].Name, Role: role, Confidence: conf, Source: "rules"})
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
	return "Give each column of a business dataset one role from this list: " + strings.Join(slices.Sorted(maps.Keys(roleTexts)), ", ") +
		", other. Answer with JSON only, column name to role.\n" + strings.Join(lines, "\n")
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
		if role := roles[tags[i].Column]; roleTexts[role] != "" {
			tags[i].Role, tags[i].Confidence, tags[i].Source = role, ModelRole, "llm"
		}
	}
	return nil
}

func (rt RoleTagger) TagRoles(ctx context.Context, g Group) ([]RoleTag, error) {
	var tags []RoleTag
	for _, t := range g.Tables {
		tags = append(tags, RuleRoles(t)...)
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
