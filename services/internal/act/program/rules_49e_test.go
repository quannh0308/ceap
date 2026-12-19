package program

import "testing"

func TestValidateRulesChecksAnAskByPlaceAndAPriceTest(t *testing.T) {
	ask, err := PlaceAskBundle(placeAsk())
	if err != nil {
		t.Fatal(err)
	}
	ask.Spec.Actions[0].Arguments["message"] = "A surcharge applies."
	if problems, _ := ValidateRules(ask); len(problems) != 1 || problems[0].Path != "actions[0].arguments.message" {
		t.Fatalf("ask %+v", problems)
	}
	price, err := PriceTestBundle(letterTest())
	if err != nil {
		t.Fatal(err)
	}
	if problems, _ := ValidateRules(price); len(problems) != 0 {
		t.Fatalf("price %+v", problems)
	}
	delete(price.Spec.Actions[0].Arguments, "setter")
	if problems, _ := ValidateRules(price); len(problems) != 1 || problems[0].Path != "actions[0].arguments.setter" {
		t.Fatalf("price with no setter %+v", problems)
	}
}
