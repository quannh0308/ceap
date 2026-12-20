package home

import (
	"context"
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/quannh0308/ceap/packs"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/check"
	cpacks "github.com/quannh0308/ceap/services/internal/understand/packs"
)

type copyTable struct {
	Dataset   dataset.Dataset         `json:"dataset"`
	Profile   []dataset.ColumnProfile `json:"profile"`
	Questions json.RawMessage         `json:"questions"`
	MinedAt   time.Time               `json:"minedAt"`
	Confirmed []string                `json:"confirmed"`
	Packs     []string                `json:"packs"`
	Findings  []check.Finding         `json:"findings"`
}

type storedCopy map[string]copyTable

func (c storedCopy) ListDatasetVersions(_ context.Context, id string) ([]dataset.Dataset, error) {
	t, ok := c[id]
	if !ok {
		return nil, nil
	}
	return []dataset.Dataset{t.Dataset}, nil
}

func (c storedCopy) ReadProfile(_ context.Context, id string, _ int) ([]dataset.ColumnProfile, error) {
	return c[id].Profile, nil
}

func (c storedCopy) result(id string) business.Result {
	var r business.Result
	if raw := c[id].Questions; len(raw) > 0 {
		_ = json.Unmarshal(raw, &r)
	}
	return r
}

var copyMains = map[string]string{
	"fin": "fin_account", "card": "card_episodes", "paysim": "paysim_full", "nyc_yellow": "nyc_yellow",
	"olist": "olist_orders_full", "online_retail": "online_retail",
}

func readCopy(t *testing.T, family string) storedCopy {
	t.Helper()
	raw, err := os.ReadFile("testdata/copies/" + family + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var c storedCopy
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatal(err)
	}
	return c
}

func copySources(t *testing.T, c storedCopy, main string) business.Sources {
	t.Helper()
	all, err := cpacks.Load(packs.Files)
	if err != nil {
		t.Fatal(err)
	}
	src := business.Sources{Versions: c, Profiles: c, Confirmed: c[main].Confirmed}
	active, _, err := ChoosePacks(context.Background(), src, main, c.result(main), all, nil)
	if err != nil {
		t.Fatal(err)
	}
	src.Packs = active
	return src
}

func copyFacts(t *testing.T, family string) Facts {
	t.Helper()
	c := readCopy(t, family)
	main := copyMains[family]
	f, err := LoadFamily(context.Background(), copySources(t, c, main), main, c.result(main))
	if err != nil {
		t.Fatal(err)
	}
	findings := map[string][]check.Finding{}
	for id := range c {
		findings[id] = c[id].Findings
	}
	x := Facts{Family: f, Questions: business.SeparateCounts(c.result(main).Questions), Answers: Answers(f)}
	x.Issues = FindIssues(f, nil, findings)
	return x
}

var factDate = regexp.MustCompile(`\b(19|20)\d\d-\d\d-\d\d\b`)

func TestStoredCopiesShowNumbersThatAddUp(t *testing.T) {
	for family := range copyMains {
		t.Run(family, func(t *testing.T) {
			x := copyFacts(t, family)
			n := FamilyNumbers(x.Family)
			checkTotals(t, n, BuildHome(x))
			checkDenominators(t, n, x)
			checkFactDates(t, n, x.Questions)
		})
	}
}

func checkTotals(t *testing.T, n Numbers, h Home) {
	t.Helper()
	var sum, contains int64
	for _, tb := range n.Tables {
		sum += tb.Rows
	}
	for _, row := range h.Contains {
		contains += row.Rows
	}
	if n.Rows != sum || h.Headline[0].Value != float64(n.Rows) || contains != n.Rows {
		t.Errorf("family total %d, tables %d, headline %v, What it contains %d", n.Rows, sum, h.Headline[0].Value, contains)
	}
}

func checkDenominators(t *testing.T, n Numbers, x Facts) {
	t.Helper()
	for i := range x.Issues {
		is := &x.Issues[i]
		sample := strings.HasSuffix(is.Label, ", in a sample") && is.Of < n.Table(is.Dataset).Rows
		if of := n.Table(is.Dataset).Rows; is.Count > is.Of || is.Of != of && !sample {
			t.Errorf("issue %s: %d of %d, table %s has %d rows", is.ID, is.Count, is.Of, is.Dataset, of)
		}
	}
	all := SuggestActions(x)
	for i := range all {
		if a := &all[i]; a.Dataset != "" && a.Count > n.Table(a.Dataset).Rows {
			t.Errorf("action %s counts %d, %s has %d rows", a.ID, a.Count, a.Dataset, n.Table(a.Dataset).Rows)
		}
	}
}

func checkFactDates(t *testing.T, n Numbers, facts []business.Fact) {
	t.Helper()
	for i := range facts {
		for _, d := range factDate.FindAllString(facts[i].Finding, -1) {
			if n.From != "" && (d < n.From || d > n.To) {
				t.Errorf("fact cites %s outside %s to %s: %s", d, n.From, n.To, facts[i].Finding)
			}
		}
	}
}
