package personal

import (
	"encoding/json"
	"os"
	"testing"
)

type textCase struct {
	Text   string `json:"text"`
	Masked string `json:"masked"`
	Found  []struct {
		Kind  string `json:"Kind"`
		Value string `json:"Value"`
	} `json:"found"`
}

func TestTextCasesMatchTheSharedFixture(t *testing.T) {
	raw, err := os.ReadFile("testdata/text-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var file struct{ Cases []textCase }
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	for _, c := range file.Cases {
		checkTextCase(t, c)
	}
}

func checkTextCase(t *testing.T, c textCase) {
	t.Helper()
	masked, found := MaskText(c.Text)
	if masked != c.Masked || len(found) != len(c.Found) {
		t.Fatalf("%q: masked %q found %v, want %q %v", c.Text, masked, found, c.Masked, c.Found)
	}
	for i, f := range found {
		if f.Kind != c.Found[i].Kind || c.Text[f.Start:f.End] != c.Found[i].Value {
			t.Fatalf("%q: match %d is %s %q", c.Text, i, f.Kind, c.Text[f.Start:f.End])
		}
	}
	kind, ok := FindInText(c.Text)
	if ok != (len(c.Found) > 0) || (ok && kind == "") {
		t.Fatalf("%q: FindInText %q %v", c.Text, kind, ok)
	}
}
