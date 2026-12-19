package writeup

import "regexp"

// shortcut: copies of askceap.causeWords, cube.feeWords, cube.keepWords and cube.doubleSign, which are unexported;
// patches/A-exports.patch exports them and points these four at the originals.
var (
	causeWords = regexp.MustCompile(`(?i)\b(cause[sd]?|because|raises?|effects?|affects?|why|reasons?|lead to|leads to|drives?|makes?)\b`)
	feeWords   = regexp.MustCompile(`(?i)\b(fees?|price[sd]?|pricing|surcharges?|surge|extra charges?)\b`)
	doubleSign = regexp.MustCompile(`(?i)\b(drop|fall|fell|decline|decrease|shrink)\w*\s+(by\s+)?-\d`)
	keepWords  = []string{"not road speed", "not demand", "goes with", "does not say why", "no change in rides larger than", "cannot separate", "needs a test", "effect unknown"}
)

// directionWords is the closed list of words that turn a number around; they may stand only inside a slot phrase.
var directionWords = regexp.MustCompile(`(?i)\b(rise[sn]?|rising|rose|fall(s|en|ing)?|fell|gr[eo]w(s|n|ing)?|drop(s|ped|ping)?|up|down|more|most|less|least|fast(er|est)|slow(er|est)|high(er|est)|low(er|est)|increase[sd]?|decrease[sd]?)\b`)
