package writeup

import "testing"

func TestOtherDataNamesThePackItsSummaryCardNames(t *testing.T) {
	in := &Inputs{Domain: Domain{State: DomainOther}, Pack: "bank"}
	if got := domainLine(in, true); got != "CEAP reads this with the Bank pack, from the data itself, and has no industry practice for it yet." {
		t.Fatalf("got %q", got)
	}
	in.PackConfirmed = true
	if got := domainLine(in, true); got != "CEAP reads this with the Bank pack, which you confirmed, and has no industry practice for it yet." {
		t.Fatalf("got %q", got)
	}
	in.Pack = ""
	if got := domainLine(in, true); got != "CEAP reads this as other data, so it uses no industry practice." {
		t.Fatalf("got %q", got)
	}
}
