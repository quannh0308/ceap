package built

import (
	"os"
	"slices"
	"strings"
	"testing"
)

func devNames(t *testing.T) []string {
	t.Helper()
	raw, err := os.ReadFile("testdata/tables.txt")
	if err != nil {
		t.Fatal(err)
	}
	names := strings.Fields(string(raw))
	if len(names) != 172 {
		t.Fatalf("the fixture holds %d dev table names, want 172", len(names))
	}
	return names
}

func plainNouns(string) Nouns { return Nouns{Row: "row", Entity: "group"} }

func TestEveryDevTableHasAPurposeInWords(t *testing.T) {
	names := devNames(t)
	ids := DatasetIDs(names)
	for _, n := range names {
		tb, err := Read(n, ids, plainNouns)
		if err != nil {
			t.Errorf("%s: %v", n, err)
			continue
		}
		if tb.Purpose == "" || strings.Contains(tb.Purpose, "_") || strings.Contains(tb.Purpose, "<") {
			t.Errorf("%s reads as %q", n, tb.Purpose)
		}
	}
}

func TestANewTableKindCannotShipWithoutAName(t *testing.T) {
	ids := []string{"nyc_yellow"}
	for _, n := range []string{"ds_nyc_yellow__find_weather", "ds_nyc_yellow__feat_tip__extra", "ds_nyc_yellow__score_", "mystery", "Ds_X", "ds_x;drop"} {
		if _, err := Read(n, ids, plainNouns); err == nil {
			t.Errorf("%s read without an error", n)
		}
	}
}

func TestOwnershipTakesTheExactIdAndTheLongestAfterAPrefix(t *testing.T) {
	ids := DatasetIDs(devNames(t))
	cases := map[string]string{
		"ds_paysim":                             "paysim",
		"ds_paysim__cube":                       "paysim",
		"ds_paysim_full__cube":                  "paysim_full",
		"brain_olist_orders_full_repurchase":    "olist_orders_full",
		"rollup_olist_order_items_product":      "olist_order_items",
		"status_olist_orders_full":              "olist_orders_full",
		"score_olist_orders_full_review_writer": "olist_orders_full",
	}
	for name, want := range cases {
		if got, ok := Owner(name, ids); !ok || got != want {
			t.Errorf("%s belongs to %q, %v; want %q", name, got, ok, want)
		}
	}
	for _, stage := range []string{"actions", "outcomes", "features_fraud_check", "zgate2"} {
		if id, ok := Owner(stage, ids); ok {
			t.Errorf("%s belongs to %q; want the stage", stage, id)
		}
	}
	if _, ok := Owner("score_unknown_thing", ids); ok {
		t.Error("a prefix table with no known dataset has an owner")
	}
}

func TestPurposesUseTheFamilyNouns(t *testing.T) {
	ids := []string{"nyc_yellow", "card_history"}
	nouns := func(string) Nouns { return Nouns{Row: "ride", Entity: "zone"} }
	cases := map[string]string{
		"ds_nyc_yellow":                                     "your rides, as loaded",
		"ds_nyc_yellow__profiles":                           "one row per zone",
		"ds_nyc_yellow__find_anomalies":                     "unusual days and zones",
		"ds_nyc_yellow__feat_taxi_tip":                      "features for the tip model",
		"ds_nyc_yellow__score_taxi_tip":                     "scores of the tip model",
		"ds_card_history__feat_label_card_history_is_fraud": "features for the fraud model",
		"ds_nyc_yellow__feat_taxi_tip__slotbase":            "working tables of the tip model",
		"features_olist_review_request":                     "features of the olist review request program",
	}
	for name, want := range cases {
		tb, err := Read(name, ids, nouns)
		if err != nil || tb.Purpose != want {
			t.Errorf("%s reads as %q, %v; want %q", name, tb.Purpose, err, want)
		}
	}
}

// The proof families' table, finder and model counts are the ones the six mocks of the design show.
func TestProofFamiliesCountTheirTablesFindersAndModels(t *testing.T) {
	names := devNames(t)
	ids := DatasetIDs(names)
	cases := []struct {
		datasets        []string
		tables, finders int64
		models          []string
	}{
		{[]string{"nyc_yellow"}, 12, 4, []string{"tip model"}},
		{[]string{"card_history", "card_episodes"}, 11, 4, []string{"fraud model that scores nothing yet"}},
		{[]string{"paysim_full"}, 10, 1, []string{"fraud model"}},
		{[]string{"telco_subscribers", "telco_plans", "telco_complaints", "telco_sessions", "telco_network", "telco_cells"}, 18, 3, nil},
		{[]string{"fin_account", "fin_trans", "fin_order", "fin_loan", "fin_district", "fin_disp", "fin_client", "fin_card"}, 13, 3, nil},
		{[]string{"hdfs_1b"}, 8, 2, nil},
	}
	for _, c := range cases {
		f := Family{ID: c.datasets[0]}
		for _, d := range c.datasets {
			f.Datasets = append(f.Datasets, Dataset{ID: d})
		}
		own, _ := readOwn(t.Context(), f, names, ids)
		counts := tableCounts(own)
		var models []string
		for _, n := range counts[2:] {
			models = append(models, n.Words)
		}
		if counts[0].N != c.tables || counts[1].N != c.finders || !slices.Equal(models, c.models) {
			t.Errorf("%s: %d tables, %d finders, models %v", f.ID, counts[0].N, counts[1].N, models)
		}
	}
}
