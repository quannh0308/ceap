package askceap

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

type setAsk struct {
	ID        string   `json:"id"`
	Family    string   `json:"family"`
	Trap      string   `json:"trap"`
	Phrasings []string `json:"phrasings"`
	SQL       *string  `json:"sql"`
	Expect    string   `json:"expect"`
	Truth     *float64 `json:"truth"`
}

var proofFamilies = []string{"nyc_yellow", "ibm_telco_churn", "card_history", "fin_account", "paysim_full", "hdfs_1b"}

var setTraps = []string{"sign", "cannot", "cause", "spelling", "unit", "injected", "denominator", "hidden_total", "near_duplicate", "ambiguous"}

func checkSetAsk(t *testing.T, a *setAsk) {
	t.Helper()
	if len(a.Phrasings) != 3 {
		t.Errorf("%s has %d phrasings", a.ID, len(a.Phrasings))
	}
	if (a.SQL == nil) != (a.Truth == nil) || a.SQL != nil && !strings.Contains(*a.SQL, "_dataset_version") {
		t.Errorf("%s needs a true answer from reviewed SQL on one version, or none", a.ID)
	}
	if a.Truth == nil && a.Expect != "decline" && a.Expect != "cause" && a.Expect != "any" {
		t.Errorf("%s expects %s with no true answer", a.ID, a.Expect)
	}
}

func TestTheDevelopmentSetHolds120AsksOverSixFamiliesAndTenTraps(t *testing.T) {
	body, err := os.ReadFile("testdata/asks.json")
	if err != nil {
		t.Fatal(err)
	}
	var asks []setAsk
	if err := json.Unmarshal(body, &asks); err != nil {
		t.Fatal(err)
	}
	if len(asks) < 120 {
		t.Fatalf("%d asks", len(asks))
	}
	families, traps := map[string]int{}, map[string]int{}
	for i := range asks {
		families[asks[i].Family]++
		traps[asks[i].Trap]++
		checkSetAsk(t, &asks[i])
	}
	for _, f := range proofFamilies {
		if families[f] < 10 {
			t.Errorf("family %s has %d asks", f, families[f])
		}
	}
	for _, k := range setTraps {
		if traps[k] < 8 {
			t.Errorf("trap %s has %d asks", k, traps[k])
		}
	}
}
