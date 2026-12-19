package program

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const (
	LeverSetPrice   = "set_price"
	EffectUntilRead = "Effect unknown until the test reads it."
	NoPricingRoute  = "Needs a pricing route: connect the route that sets your prices."
	NoFeePolicy     = "Needs a fee policy: set your peak fee before CEAP sends a price test to your pricing route."
)

// ErrNoFeePolicy refuses a route price test while the owner has set no fee policy.
var ErrNoFeePolicy = errors.New("a price test to the pricing route needs the owner's fee policy")

// StrengthWords are the labels a piece of past evidence may carry, as the reader sees them.
var StrengthWords = map[string]string{
	"observed":              "observed",
	"estimated_from_change": "estimated from a change",
	"proven_by_test":        "proven by test",
}

// FeeWords are the words a rider-facing message may hold only when the owner set a fee policy: CEAP never computes or
// guesses a fee.
var FeeWords = regexp.MustCompile(`(?i)\b(fees?|price[sd]?|pricing|surcharges?|surge|extra charges?|fares?)\b`)

var effectClaim = regexp.MustCompile(`(?i)\b(will|would) (raise|lower|cut|reduce|increase|move|shift|bring|save)\b|\b(proven|guaranteed?|certainly)\b`)

// CheckRiderText refuses a rider-facing message that names a price, fee or surcharge when no fee policy covers it, and
// one that claims an effect before a test reads it.
func CheckRiderText(text string, feePolicy bool) error {
	if !feePolicy && FeeWords.MatchString(text) {
		return errors.New("a rider-facing message may not name a price, fee or surcharge: the owner has set no fee policy")
	}
	if effectClaim.MatchString(text) {
		return errors.New("a rider-facing message may not claim an effect before a test reads it")
	}
	return nil
}

// Evidence is one past reading a price test rests on, with its strength label.
type Evidence struct {
	ID       string `json:"id"`
	Text     string `json:"text"`
	Strength string `json:"strength"`
}

// Line is the evidence as the letter and the card quote it: the reading and its strength in brackets.
func (e Evidence) Line() string {
	return fmt.Sprintf("%s (%s)", strings.TrimSuffix(strings.TrimSpace(e.Text), "."), StrengthWords[e.Strength])
}

// PowerCheck is the A/A read of the matched pairs: whether the test can see the target effect in its weeks.
type PowerCheck struct {
	Passed bool    `json:"passed"`
	MDEPct float64 `json:"mdePct"`
	Weeks  int     `json:"weeks"`
	Text   string  `json:"text"`
}

// PriceTestPlan is what a price test needs: the practice that pulls set_price, the zone-hours with one held-out zone per
// treated zone, the change to test, the power check, the past evidence and the person who accepted it. A route test also
// needs the owner's fee policy; a letter names the price setter it goes to.
type PriceTestPlan struct {
	Dataset, Place, PlanID, Mode string
	Practice, PracticeLever      string
	Setter, Change, Message      string
	Treated, Held                []string
	Hours                        []int
	Power                        PowerCheck
	Evidence                     []Evidence
	AcceptedBy                   string
	FeePolicy                    bool
}

// CheckPriceTest applies the gates of a price test: every mode needs a set_price practice, matched pairs, a passed power
// check, evidence with strength labels and a person's Accept; a route test also needs a fee policy, and a letter a
// price setter to write to. A rider-facing message passes the fee-word check.
func CheckPriceTest(p PriceTestPlan) error {
	if err := checkPriceMode(p); err != nil {
		return err
	}
	if err := checkPairs(p.Treated, p.Held, p.Hours); err != nil {
		return err
	}
	switch {
	case p.Practice == "" || p.PracticeLever != LeverSetPrice:
		return errors.New("a price test needs a practice that pulls set_price")
	case !p.Power.Passed:
		return fmt.Errorf("the power check did not pass: %s", p.Power.Text)
	case strings.TrimSpace(p.Change) == "":
		return errors.New("a price test needs the change it tests")
	case p.AcceptedBy == "":
		return errors.New("a price test needs a person's Accept")
	}
	if err := checkEvidence(p.Evidence); err != nil {
		return err
	}
	if p.Message != "" {
		return CheckRiderText(p.Message, p.Mode == PriceTestRoute && p.FeePolicy)
	}
	return nil
}

func checkPriceMode(p PriceTestPlan) error {
	switch {
	case !slices.Contains(PriceTestModes, p.Mode):
		return fmt.Errorf("a price test mode must be one of %s", strings.Join(PriceTestModes, ", "))
	case p.Mode == PriceTestRoute && !p.FeePolicy:
		return ErrNoFeePolicy
	case p.Mode == PriceTestLetter && strings.TrimSpace(p.Setter) == "":
		return errors.New("a price test letter needs the price setter it goes to")
	}
	return nil
}

func checkEvidence(ev []Evidence) error {
	if len(ev) == 0 {
		return errors.New("a price test needs the past evidence it rests on")
	}
	for _, e := range ev {
		if strings.TrimSpace(e.Text) == "" || StrengthWords[e.Strength] == "" {
			return fmt.Errorf("evidence %q needs a text and a strength label", e.ID)
		}
	}
	return nil
}

// checkPairs refuses zone-hours CEAP could not hold out: no pair, a treated zone without one held-out zone, a zone that
// is not an id, a zone in both arms, or an hour outside 0 to 23.
func checkPairs(treated, held []string, hours []int) error {
	if len(treated) == 0 || len(treated) != len(held) {
		return fmt.Errorf("a zone-hour test needs one held-out zone for each treated zone, got %d and %d", len(treated), len(held))
	}
	for i, z := range treated {
		if !zoneID.MatchString(z) || !zoneID.MatchString(held[i]) || slices.Contains(held, z) {
			return fmt.Errorf("pair %s and %s needs two different zone ids", z, held[i])
		}
	}
	if len(hours) == 0 || slices.ContainsFunc(hours, func(h int) bool { return h < 0 || h > 23 }) {
		return errors.New("every hour must be from 0 to 23, and at least one is needed")
	}
	return nil
}

// PriceTestBundle is the program of an accepted price test: one price_test action with its plan as arguments, gaps rows
// that fix each pair's arms, a 50% holdout, a manual schedule and a person's approval on every run. Its outcome reads
// rides per zone in the new versions; a letter program sends nothing.
func PriceTestBundle(p PriceTestPlan) (Bundle, error) {
	if err := CheckPriceTest(p); err != nil {
		return Bundle{}, err
	}
	if !columnName.MatchString(p.Place) {
		return Bundle{}, fmt.Errorf("column %q is not a column name", p.Place)
	}
	args, err := priceTestArguments(p)
	if err != nil {
		return Bundle{}, err
	}
	spec := Spec{Program: "price-test-" + strings.ReplaceAll(p.Dataset, "_", "-"), Dataset: p.Dataset, Gaps: "gaps.sql", Subject: p.Place,
		Actions: []Action{{Kind: KindPriceTest, Mode: p.Mode, Arguments: args}},
		Choose:  DefaultChoose, Arbitration: Arbitration{Priority: DefaultPriority}, Holdout: MaxHoldout, Success: MetricOutcomeQuery,
		Schedule: ScheduleManual, Approve: "every_run", Outcome: zoneOutcome(p.Place)}
	return encodeBundle(spec, pairGaps(p.Place, "price_test", p.Treated, p.Held, p.Hours))
}

func priceTestArguments(p PriceTestPlan) (map[string]string, error) {
	pairs, err := json.Marshal(map[string][]string{"treated": p.Treated, "held": p.Held})
	if err != nil {
		return nil, fmt.Errorf("encode the price test pairs: %w", err)
	}
	power, err := json.Marshal(p.Power)
	if err != nil {
		return nil, fmt.Errorf("encode the price test power check: %w", err)
	}
	evidence, err := json.Marshal(p.Evidence)
	if err != nil {
		return nil, fmt.Errorf("encode the price test evidence: %w", err)
	}
	args := map[string]string{"zones": strings.Join(p.Treated, ","), "hours": joinHours(p.Hours), "change": p.Change, "pairs": string(pairs),
		"power": string(power), "evidence": string(evidence), "plan_id": p.PlanID, "practice": p.Practice, "accepted_by": p.AcceptedBy}
	if p.Setter != "" {
		args["setter"] = p.Setter
	}
	if p.Message != "" {
		args["message"] = p.Message
	}
	return args, nil
}

func joinHours(hours []int) string {
	out := make([]string, len(hours))
	for i, h := range hours {
		out[i] = strconv.Itoa(h)
	}
	return strings.Join(out, ",")
}

// pairGaps names each pair zone's fixed arm for the zone-hours a test targets.
func pairGaps(place, reason string, treated, held []string, hours []int) string {
	quote := func(zs []string) string { return "'" + strings.Join(zs, "', '") + "'" }
	all := append(slices.Clone(treated), held...)
	return fmt.Sprintf(`SELECT zone AS subject,
  CASE WHEN zone IN (%s) THEN 'pair_treated' ELSE 'pair_held' END AS field,
  %s AS reason,
  to_json(named_struct('zone', zone, 'hours', %s)) AS detail
FROM (SELECT DISTINCT CAST(CAST(%s AS BIGINT) AS STRING) AS zone FROM {{dataset}}) z
WHERE zone IN (%s)
`, quote(treated), sqlText(reason), sqlText(joinHours(hours)), "`"+place+"`", quote(all))
}

func zoneOutcome(place string) *Outcome {
	return &Outcome{SQL: fmt.Sprintf("SELECT CAST(CAST(%s AS BIGINT) AS STRING) AS subject, count(*) > 0 AS succeeded FROM {{dataset}} GROUP BY 1",
		"`"+place+"`"), WindowDays: 28}
}

// RenderLetter writes the letter of a price test in letter mode from its program action: the plan, the pairs, the power
// check and the evidence with its strength. The owner sends it; CEAP runs nothing. A letter is not rider-facing.
func RenderLetter(a Action) (string, error) {
	if a.Kind != KindPriceTest || a.Mode != PriceTestLetter {
		return "", errors.New("only a price test in letter mode has a letter")
	}
	var pairs map[string][]string
	var power PowerCheck
	var evidence []Evidence
	for k, v := range map[string]any{"pairs": &pairs, "power": &power, "evidence": &evidence} {
		if err := json.Unmarshal([]byte(a.Arguments[k]), v); err != nil {
			return "", fmt.Errorf("read the price test %s: %w", k, err)
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "To: %s\n\n", a.Arguments["setter"])
	fmt.Fprintf(&b, "We propose a test of %s in zones %s at %s, with one matched zone held out for each tested zone.\n\n",
		a.Arguments["change"], strings.ReplaceAll(a.Arguments["zones"], ",", ", "), clockList(a.Arguments["hours"]))
	b.WriteString("Pairs (tested zone, held-out zone):\n")
	for i, z := range pairs["treated"] {
		fmt.Fprintf(&b, "- %s, %s\n", z, pairs["held"][i])
	}
	fmt.Fprintf(&b, "\nPower check: %s\n\nPast evidence:\n", power.Text)
	for _, e := range evidence {
		fmt.Fprintf(&b, "- %s.\n", e.Line())
	}
	fmt.Fprintf(&b, "\n%s We will share the read of rides in tested and held-out zones.\n", EffectUntilRead)
	return b.String(), nil
}

// clockList reads "16,17" as "16:00, 17:00".
func clockList(hours string) string {
	parts := strings.Split(hours, ",")
	for i, h := range parts {
		n, _ := strconv.Atoi(strings.TrimSpace(h))
		parts[i] = fmt.Sprintf("%02d:00", n)
	}
	return strings.Join(parts, ", ")
}

// CheckPriceTestAction lists what a price_test action in a program misses: a known mode, its plan arguments, a power
// check that passed, evidence with strength labels and the person who accepted it. A letter also names its price
// setter, and its rider message, if any, passes the strict fee-word check.
func CheckPriceTestAction(path string, a Action) []Problem {
	if !slices.Contains(PriceTestModes, a.Mode) {
		return []Problem{{Path: path + ".mode", Message: "must be one of " + strings.Join(PriceTestModes, ", ")}}
	}
	var out []Problem
	for _, k := range []string{"zones", "hours", "change", "pairs", "power", "evidence", "accepted_by"} {
		if strings.TrimSpace(a.Arguments[k]) == "" {
			out = append(out, Problem{Path: path + ".arguments." + k, Message: "is required for a price test"})
		}
	}
	if a.Mode == PriceTestLetter && strings.TrimSpace(a.Arguments["setter"]) == "" {
		out = append(out, Problem{Path: path + ".arguments.setter", Message: "is required for a price test letter"})
	}
	if len(out) > 0 {
		return out
	}
	var power PowerCheck
	var evidence []Evidence
	if json.Unmarshal([]byte(a.Arguments["power"]), &power) != nil || !power.Passed {
		out = append(out, Problem{Path: path + ".arguments.power", Message: "must be a power check that passed"})
	}
	if json.Unmarshal([]byte(a.Arguments["evidence"]), &evidence) != nil || checkEvidence(evidence) != nil {
		out = append(out, Problem{Path: path + ".arguments.evidence", Message: "must list past evidence, each with a text and a strength label"})
	}
	if msg := a.Arguments["message"]; msg != "" && a.Mode == PriceTestLetter {
		if err := CheckRiderText(msg, false); err != nil {
			out = append(out, Problem{Path: path + ".arguments.message", Message: err.Error()})
		}
	}
	return out
}
