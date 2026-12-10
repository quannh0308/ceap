package ask

import "testing"

func TestPersonKeyIgnoresCaseAndSpace(t *testing.T) {
	a := PersonKey([]byte("k"), " Success@Simulator.AmazonSES.com ")
	b := PersonKey([]byte("k"), "success@simulator.amazonses.com")
	if a != b || len(a) != personKeyLength || a == PersonKey([]byte("other"), "success@simulator.amazonses.com") {
		t.Fatalf("keys %s %s", a, b)
	}
}
