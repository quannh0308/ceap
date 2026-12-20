package home

import (
	"regexp"
	"slices"
	"strings"
	"testing"
)

var shopWords = regexp.MustCompile(`(?i)\b(orders?|order lines?|products?|reviews?|customers?|buyers?|online store|champions|loyal|repeat buyers?)\b`)

func homeTexts(h Home) []string {
	texts := []string{h.Sentence}
	for _, x := range h.Headline {
		texts = append(texts, x.Label+" "+x.Note)
	}
	for _, c := range h.Contains {
		texts = append(texts, c.Label)
	}
	for i := range h.Issues {
		texts = append(texts, h.Issues[i].Label+" "+h.Issues[i].Unit)
	}
	for i := range h.Actions {
		texts = append(texts, h.Actions[i].Title+" "+h.Actions[i].Why+" "+h.Actions[i].Unit)
	}
	return append(texts, h.Notes...)
}

func checkNoShopWords(t *testing.T, texts []string) {
	t.Helper()
	for _, text := range texts {
		if m := shopWords.FindString(strings.NewReplacer("standing orders", "", "standing order", "").Replace(text)); m != "" {
			t.Errorf("shop word %q in %q", m, text)
		}
	}
}

func TestNoShopWordsOrShopPagesOnFamiliesThatAreNotShops(t *testing.T) {
	for _, family := range []string{"fin", "card", "paysim", "nyc_yellow"} {
		t.Run(family, func(t *testing.T) {
			x := copyFacts(t, family)
			if x.Family.ShopActive() {
				t.Fatalf("%s reads the shop pack: %v", family, x.Family.Group.Packs)
			}
			h := BuildHome(x)
			checkNoShopWords(t, homeTexts(h))
			if h.Pages.Products || h.Pages.Customers {
				t.Errorf("pages = %+v", h.Pages)
			}
			for _, m := range x.Family.Members {
				if shopNouns[m.Role] != "" {
					t.Errorf("%s has the shop role %s", m.Dataset, m.Role)
				}
			}
		})
	}
}

func TestTheBankPackComesFromTheEvidenceOnFinAndCard(t *testing.T) {
	for _, family := range []string{"fin", "card", "paysim"} {
		x := copyFacts(t, family)
		packs := x.Family.Group.Packs
		if len(packs) != 2 || packs[1].ID() != "bank@1.1.0" {
			t.Errorf("%s packs = %v", family, packs)
		}
	}
	if h := BuildHome(copyFacts(t, "fin")); !strings.HasPrefix(h.Sentence, "Bank data: ") {
		t.Errorf("fin line 1 = %q", h.Sentence)
	}
	if x := copyFacts(t, "nyc_yellow"); len(x.Family.Group.Packs) != 1 {
		t.Errorf("taxi packs = %v", x.Family.Group.Packs)
	}
}

func TestTheCardFamilyProposesIsFraudAsTheOutcomeToLearn(t *testing.T) {
	x := copyFacts(t, "card")
	h := BuildHome(x)
	a := h.Actions[0]
	if a.Kind != KindOutcome || a.Label == nil || a.Label.Column != "is_fraud" || a.Count != 105740 {
		t.Fatalf("first action = %+v", a)
	}
	want := "is_fraud marks 105,740 of 24,937,300 card payments (0.42%)."
	if a.Title != "Learn which card payments are fraud" || !strings.HasPrefix(a.Why, want) || a.State != StateSuggested {
		t.Errorf("action %q: %q", a.Title, a.Why)
	}
	leaks := map[string]bool{}
	for _, k := range a.Label.Leakage {
		leaks[k.Dataset+"."+k.Column] = true
	}
	for _, col := range []string{"card_history.scenario", "card_history.scenario_id", "card_history.episode", "card_history.is_probe",
		"card_history.split", "card_history.origin", "card_episodes.kind", "card_episodes.compromised_at", "card_episodes.stolen_at"} {
		if !leaks[col] {
			t.Errorf("%s is not leakage: %v", col, leaks)
		}
	}
	if leaks["card_episodes.card"] || leaks["card_history.amount"] {
		t.Errorf("a join key or a plain feature is leakage: %v", leaks)
	}
}

func TestPaySimMarksIsFlaggedFraudAsTheRuleNotALabel(t *testing.T) {
	x := copyFacts(t, "paysim")
	if len(x.Family.Labels) != 1 {
		t.Fatalf("labels = %+v", x.Family.Labels)
	}
	l := x.Family.Labels[0]
	if l.Column != "is_fraud" || l.Rule != "is_flagged_fraud" {
		t.Errorf("label = %+v", l)
	}
	var leaks []string
	for _, k := range l.Leakage {
		leaks = append(leaks, k.Column)
	}
	if !slices.Equal(leaks, []string{"newbalance_orig", "newbalance_dest"}) {
		t.Errorf("the balances after the transfer must be leakage, got %v", leaks)
	}
}

func TestOlistAndOnlineRetailKeepTheShopPackFromTheSuggestion(t *testing.T) {
	for _, family := range []string{"olist", "online_retail"} {
		x := copyFacts(t, family)
		if !x.Family.ShopActive() || len(x.Family.Labels) != 0 {
			t.Errorf("%s packs %v labels %v", family, x.Family.Group.Packs, x.Family.Labels)
		}
	}
}
