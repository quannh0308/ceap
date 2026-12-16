package business

import (
	"context"
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
)

func TestRuleRolesReadNamesTypesAndProfiles(t *testing.T) {
	g := shopGroup()
	price := col("unit_price", "double", 500, 1000)
	price.Mean = ptr(3.5)
	g.Tables[0].Columns = append(g.Tables[0].Columns, price, col("blob", "string", 999, 1000))
	got := map[string]RoleTag{}
	for _, r := range RuleRoles(g.Tables[0]) {
		got[r.Column] = r
	}
	want := map[string]string{"order_id": "key", "customer_id": "person", "bought_at": "time", "status": "status", "unit_price": "amount"}
	for c, role := range want {
		if got[c].Role != role || got[c].Confidence < ConfidentRole || got[c].Source != "rules" {
			t.Errorf("%s = %+v, want %s", c, got[c], role)
		}
	}
	if got["blob"].Confidence >= ConfidentRole {
		t.Fatalf("blob = %+v, want low confidence", got["blob"])
	}
}

type countingEmbedder struct{ calls int }

func (c *countingEmbedder) Embed(_ context.Context, text string) ([]float32, error) {
	c.calls++
	v := make([]float32, 3)
	for i, k := range []string{"text", "money", "time"} {
		if strings.Contains(strings.ToLower(text), k) {
			v[i] = 1
		}
	}
	return v, nil
}

type mapCache map[string][]float32

func (m mapCache) GetVector(_ context.Context, key string) (vec []float32, found bool, err error) {
	v, ok := m[key]
	return v, ok, nil
}

func (m mapCache) PutVector(_ context.Context, key string, v []float32) error {
	m[key] = v
	return nil
}

func TestTagRolesUsesCachedEmbeddingsThenTheModel(t *testing.T) {
	tb := Table{Dataset: "notes", Version: 1, Columns: []dataset.ColumnProfile{col("comment_text", "string", 999, 1000), col("zz", "string", 999, 1000)}}
	g := Group{Main: "notes", Tables: []Table{tb}}
	emb, cache := &countingEmbedder{}, mapCache{}
	conv := &fakeConverse{reply: `{"zz": "category"}`}
	tagger := RoleTagger{Embed: emb, Converse: conv, Model: "m", Cache: cache}
	tags, err := tagger.TagRoles(t.Context(), g)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]RoleTag{}
	for _, r := range tags {
		got[r.Column] = r
	}
	if got["comment_text"].Role != "text" || got["comment_text"].Source != "embedding" {
		t.Fatalf("comment_text = %+v", got["comment_text"])
	}
	if got["zz"].Role != "category" || got["zz"].Source != "llm" || len(conv.prompts) != 1 {
		t.Fatalf("zz = %+v, prompts %d", got["zz"], len(conv.prompts))
	}
	first := emb.calls
	if _, err := tagger.TagRoles(t.Context(), g); err != nil || emb.calls != first {
		t.Fatalf("second run embedded %d more times", emb.calls-first)
	}
}

func TestTagRolesKeepsRulesWhenTheModelInventsARole(t *testing.T) {
	g := Group{Main: "n", Tables: []Table{{Dataset: "n", Columns: []dataset.ColumnProfile{col("zz", "string", 999, 1000)}}}}
	tagger := RoleTagger{Embed: &countingEmbedder{}, Converse: &fakeConverse{reply: `{"zz": "wizard"}`}, Model: "m", Cache: mapCache{}}
	tags, _ := tagger.TagRoles(t.Context(), g)
	if len(tags) != 1 || tags[0].Source != "rules" {
		t.Fatalf("tags = %+v", tags)
	}
}

func TestJoinedIDsAddConfirmedJoinsOnce(t *testing.T) {
	src := Sources{Programs: []program.Version{{ID: "p", DatasetID: "olist_orders", SpecYAML: "joins:\n  reviews: olist_reviews\n"}}, Confirmed: []string{"olist_reviews", "olist_customers", "olist_orders"}}
	ids, found := joinedIDs("olist_orders", src)
	if len(ids) != 2 || found[0].Source != LinkProgram || found[1].Dataset != "olist_customers" || found[1].Source != LinkConfirmed {
		t.Fatalf("ids %v found %+v", ids, found)
	}
	if NameMatch("olist_customers", "olist_orders") != 0.33 || NameMatch("a", "a") != 1 {
		t.Fatalf("name match = %v", NameMatch("olist_customers", "olist_orders"))
	}
}

func TestNearestRoleNeedsSimilarityAndAMargin(t *testing.T) {
	protos := map[string][]float32{"text": {1, 0, 0}, "amount": {0, 1, 0}}
	if role, conf := nearestRole([]float32{1, 0.1, 0}, protos); role != "text" || conf < EmbeddedRole || conf >= ConfidentRole {
		t.Fatalf("role %s conf %v", role, conf)
	}
	if role, _ := nearestRole([]float32{1, 1, 0}, protos); role != "" {
		t.Fatalf("a tie gave %s", role)
	}
	if role, _ := nearestRole([]float32{0, 0, 1}, protos); role != "" {
		t.Fatalf("no similarity gave %s", role)
	}
}
