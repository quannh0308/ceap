package personal

import (
	"encoding/json"
	"os"
	"testing"
)

type cases struct {
	Detect []struct {
		Column string   `json:"column"`
		Values []string `json:"values"`
		Kind   string   `json:"kind"`
	} `json:"detect"`
	Normalise []struct {
		Kind string `json:"kind"`
		In   string `json:"in"`
		Out  string `json:"out"`
	} `json:"normalise"`
	Hash []struct {
		Key  string `json:"key"`
		Kind string `json:"kind"`
		In   string `json:"in"`
		Out  string `json:"out"`
	} `json:"hash"`
}

func loadCases(t *testing.T) cases {
	t.Helper()
	raw, err := os.ReadFile("../../../../packs/testdata/personal-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var c cases
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestDetectMatchesTheSharedCases(t *testing.T) {
	for _, c := range loadCases(t).Detect {
		f, _ := Detect(c.Column, c.Values, "")
		if f.Kind != c.Kind {
			t.Errorf("%s: kind %q, want %q", c.Column, f.Kind, c.Kind)
		}
	}
}

func TestNormaliseMatchesTheSharedCases(t *testing.T) {
	for _, c := range loadCases(t).Normalise {
		if got := Normalise(c.Kind, c.In); got != c.Out {
			t.Errorf("%s %q: %q, want %q", c.Kind, c.In, got, c.Out)
		}
	}
}

func TestHashMatchesPython(t *testing.T) {
	for _, c := range loadCases(t).Hash {
		if got := Hash([]byte(c.Key), c.Kind, c.In); got != c.Out {
			t.Errorf("%s %q: %s, want %s", c.Kind, c.In, got, c.Out)
		}
	}
}

func TestFindingNamesItsReasonAndNormaliser(t *testing.T) {
	values := []string{"0912345678", "0912345678", "0912345678", "0912345678", "0912345678",
		"0912345678", "0912345678", "0912345678", "0912345678", "call me"}
	f, ok := Detect("phone", values, "")
	if !ok || f.Normaliser != "phone@1" || f.Reason != "90% of 10 sampled values are phone numbers" {
		t.Fatalf("got %+v", f)
	}
}

func TestPackHintAndPlainColumns(t *testing.T) {
	if f, _ := Detect("so_cmt", []string{"x"}, "citizen_id"); f.Kind != "citizen_id" {
		t.Errorf("hint: %+v", f)
	}
	if _, ok := Detect("amount", []string{"", " "}, ""); ok {
		t.Error("empty values must not be personal")
	}
	if Normalise("unknown", " A  b ") != "a b" {
		t.Error("unknown kind must fall back to text")
	}
}

func TestBirthCodeAndCheckDigits(t *testing.T) {
	for v, want := range map[string]bool{"706213": true, "701332": false, "7062131010": true, "7062131011": false, "x": false} {
		if IsBirthCode(v) != want {
			t.Errorf("birth code %s: want %v", v, want)
		}
	}
	if !IsIBAN("GB82WEST12345698765432") || IsIBAN("GB83WEST12345698765432") {
		t.Error("iban check")
	}
	if !PassesLuhn("4111111111111111") || PassesLuhn("4111111111111112") {
		t.Error("luhn check")
	}
}

func TestFindInTextFindsEachKindAndSkipsPlainNumbers(t *testing.T) {
	hits := map[string]string{
		"mail an@example.com now":          "email",
		"call +84 912 345 678 today":       "phone",
		"card 4111 1111 1111 1111 ok":      "card_number",
		"id 001203004567.":                 "citizen_id",
		"iban GB82 WEST 1234 5698 7654 32": "account_number",
	}
	for text, want := range hits {
		if kind, ok := FindInText(text); !ok || kind != want {
			t.Errorf("%q: %q %v, want %q", text, kind, ok, want)
		}
	}
	for _, text := range []string{"3000 rows, 2939 filled, 412 distinct", "2018-06-08 10:00:00", "C1231006815", "order 46a03e9baf1eca1ca00b74f803e6c785", "price 1864.28", "1734278400000.5"} {
		if kind, ok := FindInText(text); ok {
			t.Errorf("%q flagged as %s", text, kind)
		}
	}
}
