package writeup

import (
	"strings"
	"testing"
)

func TestMediaFactsNameStableGroupsOnly(t *testing.T) {
	cols, err := ReadMediaFacts([]byte(`{"columns":[
	 {"column":"note","kind":"text","values":900,"maskedShare":0.02,"lengthP50":120,"languages":[{"language":"en","share":0.9}],
	  "stable":true,"groups":[{"share":0.6,"name":"Engine stalls"},{"share":0.4,"name":"Brake noise"}],"why":"two samples agree on 91% of groups"},
	 {"column":"photo","kind":"image","values":50,"stable":false,"groups":[{"share":1,"name":null}],"why":"two samples agree on 40% of groups"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	facts := MediaFacts(cols)
	var all []string
	for _, f := range facts {
		all = append(all, f.Text)
	}
	text := strings.Join(all, " | ")
	for _, want := range []string{"en 90%", "Engine stalls 60%", "2.0% of values held a personal value", "photo form no stable groups"} {
		if !strings.Contains(text, want) {
			t.Fatalf("facts %q miss %q", text, want)
		}
	}
	if strings.Contains(text, "null") {
		t.Fatalf("facts %q name an unnamed group", text)
	}
}
