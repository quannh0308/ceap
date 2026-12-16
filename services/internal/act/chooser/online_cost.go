package chooser

import (
	"math"

	"github.com/quannh0308/ceap/services/internal/act/program"
)

const (
	LambdaUSDPerRequest     = 0.20 / 1e6
	LambdaUSDPerGBSecondArm = 0.0000133334
	DynamoUSDPerRead        = 0.125 / 1e6
	DynamoUSDPerWrite       = 0.625 / 1e6
	ScorerMemoryGB          = 0.5
	ScorerSecondsPerScore   = 0.02
)

// OnlineCost is the monthly cost of scoring each new record as it arrives.
type OnlineCost struct {
	ScoresPerMonth int
	USDPerMonth    float64
}

func estimateOnline(spec program.Spec, rows int) *OnlineCost {
	if spec.Rank == nil || !spec.Rank.Online() {
		return nil
	}
	perScore := LambdaUSDPerRequest + ScorerMemoryGB*ScorerSecondsPerScore*LambdaUSDPerGBSecondArm + DynamoUSDPerRead + DynamoUSDPerWrite
	return &OnlineCost{ScoresPerMonth: rows, USDPerMonth: math.Round(float64(rows)*perScore*100) / 100}
}
