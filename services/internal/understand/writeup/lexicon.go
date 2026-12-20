package writeup

import (
	"regexp"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/understand/askceap"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
)

var (
	causeWords = askceap.CauseWords
	feeWords   = program.FeeWords
	doubleSign = cube.DoubleSign
	keepWords  = cube.KeepWords
)

// directionWords is the closed list of words that turn a number around; they may stand only inside a slot phrase.
var directionWords = regexp.MustCompile(`(?i)\b(rise[sn]?|rising|rose|fall(s|en|ing)?|fell|gr[eo]w(s|n|ing)?|drop(s|ped|ping)?|up|down|more|most|less|least|fast(er|est)|slow(er|est)|high(er|est)|low(er|est)|increase[sd]?|decrease[sd]?|above|below)\b`)
