package writeup

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var proofFamilies = []string{"nyc_yellow", "card_history", "paysim_full", "telco_subscribers", "fin_account", "hdfs_1b"}

func TestTheSixProofFixturesHoldTheirFactsAndNoAccountID(t *testing.T) {
	for _, fam := range proofFamilies {
		raw, err := os.ReadFile(filepath.Join("testdata", fam+".json"))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), "945304529654") {
			t.Fatalf("%s holds the dev account id", fam)
		}
		var f struct {
			Family string `json:"family"`
			Main   struct {
				Table   string
				Version int
			} `json:"main"`
			Tables []json.RawMessage `json:"tables"`
			Story  json.RawMessage   `json:"story"`
			Runs   []json.RawMessage `json:"runs"`
		}
		if err := json.Unmarshal(raw, &f); err != nil {
			t.Fatalf("%s: %v", fam, err)
		}
		if f.Family != fam || f.Main.Table == "" || f.Main.Version == 0 || len(f.Tables) == 0 || len(f.Story) == 0 || len(f.Runs) == 0 {
			t.Fatalf("%s misses facts: %+v", fam, f.Main)
		}
	}
}

func TestTheDevTableNamesAreTheOneHundredSeventyOne(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "built", "testdata", "tables.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if n := len(strings.Fields(string(raw))); n != 171 {
		t.Fatalf("%d table names", n)
	}
}
