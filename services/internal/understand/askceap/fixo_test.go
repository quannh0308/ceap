package askceap

import "testing"

func TestACodeReadsOnceInItsWords(t *testing.T) {
	got := PlainCodes("VYBER (cash withdrawal) transactions grow faster than VYBER KARTOU ones and PRIJEM (credit/income) ones")
	if got != "cash withdrawal transactions grow faster than card withdrawal ones and money in ones" {
		t.Fatalf("got %q", got)
	}
}
