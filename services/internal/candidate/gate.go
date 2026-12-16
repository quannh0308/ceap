package candidate

import (
	"fmt"
	"math"
)

const DefaultChallengerShare = 0.2

// Spend is the program's daily spend cap and the fills a day is expected to need.
type Spend struct {
	CapUSD      float64
	DailyVolume int
}

func GateOffline(c Scorecard, champion *Scorecard, spend Spend) (status, reason string) {
	if c.Rows < MinSetRows {
		return StatusScored, fmt.Sprintf("needs %d evaluation rows, has %d", MinSetRows, c.Rows)
	}
	if ok, why := checkSpend(c, spend); !ok {
		return StatusOfflineFailed, why
	}
	if champion == nil {
		return StatusOfflinePassed, "no champion yet"
	}
	if c.CI95[0] <= champion.CI95[1] {
		return StatusOfflineFailed, fmt.Sprintf("%s lower bound %.3f is not above the champion's upper bound %.3f", c.Metric, c.CI95[0], champion.CI95[1])
	}
	return StatusOfflinePassed, fmt.Sprintf("%s lower bound %.3f is above the champion's upper bound %.3f, and %s", c.Metric, c.CI95[0], champion.CI95[1], describeSpend(c, spend))
}

func checkSpend(c Scorecard, spend Spend) (ok bool, reason string) {
	if c.CostPerAction <= 0 {
		return true, ""
	}
	if c.Value <= 0 {
		return false, fmt.Sprintf("costs $%.5f per action and filled nothing right", c.CostPerAction)
	}
	if c.CostPerCorrect*float64(spend.DailyVolume) > spend.CapUSD {
		return false, fmt.Sprintf("%s, over the daily spend cap of $%.2f", describeSpend(c, spend), spend.CapUSD)
	}
	return true, ""
}

func describeSpend(c Scorecard, spend Spend) string {
	return fmt.Sprintf("$%.5f per correct fill x %d fills a day = $%.4f a day against a cap of $%.2f",
		c.CostPerCorrect, spend.DailyVolume, c.CostPerCorrect*float64(spend.DailyVolume), spend.CapUSD)
}

type ArmResult struct {
	Outcomes, Successes int
}

func (a ArmResult) rate() float64 {
	if a.Outcomes == 0 {
		return 0
	}
	return float64(a.Successes) / float64(a.Outcomes)
}

func UpliftInterval(arm, holdout ArmResult) [2]float64 {
	uplift := arm.rate() - holdout.rate()
	se := math.Sqrt(variance(arm) + variance(holdout))
	return [2]float64{uplift - 1.96*se, uplift + 1.96*se}
}

func variance(a ArmResult) float64 {
	if a.Outcomes == 0 {
		return 0
	}
	p := a.rate()
	return p * (1 - p) / float64(a.Outcomes)
}

func DecideLive(champion, challenger, holdout ArmResult, minOutcomes int) (promote bool, reason string) {
	if challenger.Outcomes < minOutcomes || champion.Outcomes < minOutcomes || holdout.Outcomes < minOutcomes {
		return false, fmt.Sprintf("needs %d outcomes per arm", minOutcomes)
	}
	chal, champ := UpliftInterval(challenger, holdout), UpliftInterval(champion, holdout)
	if chal[0] <= champ[1] {
		return false, fmt.Sprintf("challenger uplift %.3f..%.3f is not above the champion's %.3f..%.3f", chal[0], chal[1], champ[0], champ[1])
	}
	return true, fmt.Sprintf("challenger uplift %.3f..%.3f is above the champion's %.3f..%.3f", chal[0], chal[1], champ[0], champ[1])
}
