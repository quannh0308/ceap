package domain

import (
	"math"
	"slices"
	"strconv"

	"github.com/quannh0308/ceap/services/internal/understand/askceap"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
)

const (
	ResultInForce     = "in_force"
	ResultAgrees      = "agrees"
	ResultAgainst     = "against"
	ResultSaysNothing = "says_nothing"
	ResultFailed      = "failed"

	NoiseBand      = 0.05
	StandsOutTimes = 3.0
	SlowShare      = 0.6
	MostShare      = 50.0
)

// Evidence is what a check read: the groups of its 47 plan, or the strength and numbers of a stored 46b answer.
type Evidence struct {
	Groups   []askceap.Group
	Strength string
	Numbers  map[string]float64
}

// Rule reads a check's evidence into one result and the numbers that show it.
type Rule struct {
	Read func(e Evidence) (result string, n map[string]float64)
	// Plan says the rule reads a plan's groups, not a stored answer.
	Plan bool
	// ReadsChange says the rule reads a change that is the practice itself, so an estimated answer may count.
	ReadsChange bool
}

// Rules are the named rules a playbook check may use.
var Rules = map[string]Rule{
	"peak_minute_price":        {Read: peakMinutePrice, Plan: true},
	"in_force_all_months":      {Read: inForceAllMonths},
	"change_is_peak_only":      {Read: changeIsPeakOnly, ReadsChange: true},
	"slow_hours_stand_out":     {Read: slowHoursStandOut},
	"top_rate_stands_out":      {Read: topRateStandsOut},
	"riskiest_band_is_largest": {Read: riskiestBandIsLargest},
	"one_template_holds_most":  {Read: oneTemplateHoldsMost},
}

func round(v float64, digits int) float64 {
	p := math.Pow(10, float64(digits))
	return math.Round(v*p) / p
}

// peakMinutePrice agrees when the fare per minute at the busiest hour by rides is above the quietest hour's by more
// than the noise band; anything else says nothing, because a metered fare per mile rises in slow traffic on its own.
func peakMinutePrice(e Evidence) (result string, n map[string]float64) {
	if len(e.Groups) < 2 {
		return ResultSaysNothing, nil
	}
	busy, quiet := e.Groups[0], e.Groups[0]
	for _, g := range e.Groups[1:] {
		if g.Values["rides"] > busy.Values["rides"] {
			busy = g
		}
		if g.Values["rides"] < quiet.Values["rides"] {
			quiet = g
		}
	}
	n = map[string]float64{}
	for prefix, g := range map[string]askceap.Group{"busiest": busy, "quietest": quiet} {
		hour, _ := strconv.Atoi(firstKey(g))
		n[prefix+"_hour"], n[prefix+"_rides"] = float64(hour), g.Values["rides"]
		n[prefix+"_fare_per_mile"], n[prefix+"_fare_per_minute"] = round(g.Values["fare_per_mile"], 2), round(g.Values["fare_per_minute"], 3)
		n[prefix+"_mph"] = round(g.Values["mph"], 1)
	}
	if busy.Values["fare_per_minute"] > quiet.Values["fare_per_minute"]*(1+NoiseBand) {
		return ResultAgrees, n
	}
	return ResultSaysNothing, n
}

func firstKey(g askceap.Group) string {
	if len(g.Keys) == 0 {
		return ""
	}
	return g.Keys[0]
}

// inForceAllMonths is in force when the charge is in force in every month of the data.
func inForceAllMonths(e Evidence) (result string, n map[string]float64) {
	in, months := e.Numbers["in_force"], e.Numbers["months"]
	n = map[string]float64{"in_force_months": in, "months": months}
	if months > 0 && in == months {
		return ResultInForce, n
	}
	return ResultSaysNothing, n
}

// changeIsPeakOnly says nothing unless the change it reads applies only in peak hours; then a rise agrees.
func changeIsPeakOnly(e Evidence) (result string, n map[string]float64) {
	n = map[string]float64{"step": e.Numbers["step"]}
	if e.Numbers["peak_only"] == 1 && e.Numbers["step"] > 0 {
		return ResultAgrees, n
	}
	return ResultSaysNothing, n
}

// slowHoursStandOut agrees when the slowest hour is at most 60% of the fastest hour's speed.
func slowHoursStandOut(e Evidence) (result string, n map[string]float64) {
	slow, fast := e.Numbers["v_0"], e.Numbers["v_other"]
	n = map[string]float64{"slowest_hour": e.Numbers["hour_0"], "slowest_mph": slow, "fastest_hour": e.Numbers["hour_other"], "fastest_mph": fast}
	if slow > 0 && fast > 0 && slow <= SlowShare*fast {
		return ResultAgrees, n
	}
	return ResultSaysNothing, n
}

// topRateStandsOut agrees when the riskiest group's outcome rate is at least three times the next group's, on at
// least 20 outcome rows.
func topRateStandsOut(e Evidence) (result string, n map[string]float64) {
	top, next := e.Numbers["rate_0"], e.Numbers["rate_1"]
	n = map[string]float64{"top_rate": top, "next_rate": next}
	if e.Numbers["events_0"] < cube.MinQuestionEvents || top <= 0 {
		return ResultSaysNothing, n
	}
	if next > 0 {
		n["times"] = round(top/next, 1)
	}
	if next == 0 || top >= StandsOutTimes*next {
		return ResultAgrees, n
	}
	return ResultSaysNothing, n
}

// riskiestBandIsLargest agrees when the amount band with the highest outcome rate is the largest band, and speaks
// against it when that band is the smallest.
func riskiestBandIsLargest(e Evidence) (result string, n map[string]float64) {
	var highs []float64
	for i := 0; ; i++ {
		v, ok := e.Numbers["label_"+strconv.Itoa(i)+"_1"]
		if !ok {
			break
		}
		highs = append(highs, v)
	}
	n = map[string]float64{"top_rate": e.Numbers["rate_0"]}
	if len(highs) < 2 {
		return ResultSaysNothing, n
	}
	n["riskiest_low"], n["riskiest_high"] = e.Numbers["label_0_0"], highs[0]
	switch highs[0] {
	case slices.Max(highs):
		return ResultAgrees, n
	case slices.Min(highs):
		return ResultAgainst, n
	}
	return ResultSaysNothing, n
}

// oneTemplateHoldsMost agrees when one template holds at least half of the warning lines, so alerts on single lines
// would mostly repeat one template.
func oneTemplateHoldsMost(e Evidence) (result string, n map[string]float64) {
	share := e.Numbers["of_level"]
	n = map[string]float64{"of_level": share, "top_template": e.Numbers["top_0"]}
	if share >= MostShare {
		return ResultAgrees, n
	}
	return ResultSaysNothing, n
}
