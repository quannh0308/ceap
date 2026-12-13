package candidate

import (
	"fmt"
	"math"
)

const DefaultChallengerShare = 0.2

func GateOffline(c Scorecard, champion *Scorecard, costCap float64) (status, reason string) {
	if c.Rows < MinSetRows {
		return StatusScored, fmt.Sprintf("needs %d evaluation rows, has %d", MinSetRows, c.Rows)
	}
	if costCap > 0 && c.CostPerAction > costCap {
		return StatusOfflineFailed, fmt.Sprintf("costs $%.5f per action, over the cap of $%.5f", c.CostPerAction, costCap)
	}
	if champion == nil {
		return StatusOfflinePassed, "no champion yet"
	}
	if c.Value <= champion.CI95[0] {
		return StatusOfflineFailed, fmt.Sprintf("%s %.3f does not beat the champion's lower bound %.3f", c.Metric, c.Value, champion.CI95[0])
	}
	return StatusOfflinePassed, fmt.Sprintf("%s %.3f beats the champion's lower bound %.3f", c.Metric, c.Value, champion.CI95[0])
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

func LiftInterval(arm, holdout ArmResult) [2]float64 {
	lift := arm.rate() - holdout.rate()
	se := math.Sqrt(variance(arm) + variance(holdout))
	return [2]float64{lift - 1.96*se, lift + 1.96*se}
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
	chal, champ := LiftInterval(challenger, holdout), LiftInterval(champion, holdout)
	if chal[0] <= champ[1] {
		return false, fmt.Sprintf("challenger lift %.3f..%.3f is not above the champion's %.3f..%.3f", chal[0], chal[1], champ[0], champ[1])
	}
	return true, fmt.Sprintf("challenger lift %.3f..%.3f is above the champion's %.3f..%.3f", chal[0], chal[1], champ[0], champ[1])
}
