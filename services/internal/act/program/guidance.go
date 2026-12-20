package program

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v4"
)

// GuidancePlan is what a guidance program needs from CEAP's plan: the matched pairs, the place column, the hours and
// the message the owner's system shows.
type GuidancePlan struct {
	Dataset, Place, Hours, Message string
	Treated, Held                  []string
}

var zoneID = regexp.MustCompile(`^\d{1,6}$`)

// GuidanceBundle is the program of a guidance plan: one guidance action whose executor is the route kind, gaps rows
// that name each pair zone's fixed arm, and a 50% holdout that the pairs carry.
func GuidanceBundle(p GuidancePlan) (Bundle, error) {
	if len(p.Treated) == 0 || len(p.Treated) != len(p.Held) {
		return Bundle{}, fmt.Errorf("a guidance program needs one held-out zone for each treated zone, got %d and %d", len(p.Treated), len(p.Held))
	}
	all := append(slices.Clone(p.Treated), p.Held...)
	for _, z := range all {
		if !zoneID.MatchString(z) {
			return Bundle{}, fmt.Errorf("zone %q is not a zone id", z)
		}
	}
	quote := func(zs []string) string { return "'" + strings.Join(zs, "', '") + "'" }
	gaps := fmt.Sprintf(`SELECT zone AS subject,
  CASE WHEN zone IN (%s) THEN 'pair_treated' ELSE 'pair_held' END AS field,
  'busy here now' AS reason,
  to_json(named_struct('zone', zone, 'hours', %s, 'message', %s)) AS detail
FROM (SELECT DISTINCT CAST(CAST(%s AS BIGINT) AS STRING) AS zone FROM {{dataset}}) z
WHERE zone IN (%s)
`, quote(p.Treated), sqlText(p.Hours), sqlText(p.Message), "`"+p.Place+"`", quote(all))
	spec := Spec{Program: "guidance-" + strings.ReplaceAll(p.Dataset, "_", "-"), Dataset: p.Dataset, Gaps: "gaps.sql", Subject: p.Place,
		Actions: []Action{{Kind: "guidance", Mode: "webhook", Arguments: map[string]string{"zones": strings.Join(p.Treated, ","), "hours": p.Hours, "message": p.Message}}},
		Choose:  DefaultChoose, Arbitration: Arbitration{Priority: DefaultPriority}, Holdout: MaxHoldout, Success: "outcome_query", Schedule: "daily 06:00",
		Outcome: &Outcome{SQL: fmt.Sprintf("SELECT CAST(CAST(%s AS BIGINT) AS STRING) AS subject, count(*) > 0 AS succeeded FROM {{dataset}} GROUP BY 1", "`"+p.Place+"`"), WindowDays: 28}}
	body, err := yaml.Marshal(spec)
	if err != nil {
		return Bundle{}, fmt.Errorf("encode the guidance program: %w", err)
	}
	return Bundle{Spec: spec, SpecYAML: string(body), GapsSQL: gaps}, nil
}

func sqlText(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

// PushSlot is one zone-hour of an accepted peak push: the zone, its held-out pair zone, the peak hour, the send time
// and the text the owner's app shows.
type PushSlot struct {
	Zone   string `json:"zone"`
	Held   string `json:"held"`
	At     string `json:"at"`
	SendAt string `json:"sendAt"`
	Text   string `json:"text"`
}

// PeakPushPlan is what a peak push program needs from CEAP's proposal.
type PeakPushPlan struct {
	Dataset, Place, PlanID string
	Slots                  []PushSlot
}

// PushPlanMessage is the one plan JSON the owner's route receives on Accept: zones, hours, send times, text and the
// control zones that get no push.
type PushPlanMessage struct {
	PlanID  string     `json:"planId"`
	Zones   []string   `json:"zones"`
	Control []string   `json:"control"`
	Slots   []PushSlot `json:"slots"`
}

// PeakPushBundle is the program of an accepted peak push: one guidance action through the owner's route webhook that
// carries the plan JSON, gaps rows that fix each pair's arms, a 50% holdout, a manual schedule and a person's approval
// on every run.
func PeakPushBundle(p PeakPushPlan) (Bundle, error) {
	msg, err := pushMessage(p)
	if err != nil {
		return Bundle{}, err
	}
	plan, err := json.Marshal(msg)
	if err != nil {
		return Bundle{}, fmt.Errorf("encode the push plan: %w", err)
	}
	hours := make([]string, 0, len(p.Slots))
	for _, s := range p.Slots {
		hours = append(hours, s.At)
	}
	g, err := GuidanceBundle(GuidancePlan{Dataset: p.Dataset, Place: p.Place, Hours: strings.Join(hours, ","), Message: p.Slots[0].Text,
		Treated: pairSide(p.Slots, true), Held: pairSide(p.Slots, false)})
	if err != nil {
		return Bundle{}, err
	}
	spec := g.Spec
	spec.Program = "peak-push-" + strings.ReplaceAll(p.Dataset, "_", "-")
	spec.Schedule, spec.Approve = ScheduleManual, "every_run"
	spec.Actions[0].Arguments["plan_id"], spec.Actions[0].Arguments["plan"] = p.PlanID, string(plan)
	return encodeBundle(spec, g.GapsSQL)
}

// pushMessage checks the slots and builds the plan JSON; it refuses a slot whose zone or held-out zone is not an id.
func pushMessage(p PeakPushPlan) (PushPlanMessage, error) {
	if len(p.Slots) == 0 || p.PlanID == "" {
		return PushPlanMessage{}, errors.New("a peak push needs a plan id and at least one zone-hour")
	}
	m := PushPlanMessage{PlanID: p.PlanID, Slots: p.Slots}
	for _, s := range p.Slots {
		if !zoneID.MatchString(s.Zone) || !zoneID.MatchString(s.Held) || s.Zone == s.Held {
			return PushPlanMessage{}, fmt.Errorf("slot %s at %s needs a zone id and a different held-out zone id", s.Zone, s.At)
		}
		if !slices.Contains(m.Zones, s.Zone) {
			m.Zones = append(m.Zones, s.Zone)
		}
		if !slices.Contains(m.Control, s.Held) {
			m.Control = append(m.Control, s.Held)
		}
	}
	return m, nil
}

// pairSide is the treated or the held-out zone of each distinct pair, in slot order.
func pairSide(slots []PushSlot, treated bool) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range slots {
		if seen[s.Zone+"|"+s.Held] {
			continue
		}
		seen[s.Zone+"|"+s.Held] = true
		out = append(out, map[bool]string{true: s.Zone, false: s.Held}[treated])
	}
	return out
}

// Titled gives a bundle its title in words and encodes it again.
func Titled(b Bundle, title string) (Bundle, error) {
	if title == "" {
		return b, nil
	}
	b.Spec.Title = title
	return encodeBundle(b.Spec, b.GapsSQL)
}

func encodeBundle(spec Spec, gaps string) (Bundle, error) {
	body, err := yaml.Marshal(spec)
	if err != nil {
		return Bundle{}, fmt.Errorf("encode the %s program: %w", spec.Program, err)
	}
	return Bundle{Spec: spec, SpecYAML: string(body), GapsSQL: gaps}, nil
}

// WarningPlan is what a risky merchant warning program needs: the card table's card, merchant code, time and fraud
// label columns, the merchant code, the text and the window.
type WarningPlan struct {
	Dataset, Card, MCCColumn, Time, Label string
	MCC, PlanID, Message                  string
	Days                                  int
}

var (
	columnName = regexp.MustCompile(`^[a-z_][a-z0-9_]{0,62}$`)
	mccCode    = regexp.MustCompile(`^\d{3,4}$`)
)

// WarningBundle is the program of an accepted merchant warning: a route action to the issuer's own webhook, gaps rows
// for every card seen at the merchant code in the last days of data, half held out at random and fixed by the plan
// id, and an outcome of no fraud row per card in the window after.
func WarningBundle(p WarningPlan) (Bundle, error) {
	for _, c := range []string{p.Card, p.MCCColumn, p.Time, p.Label} {
		if !columnName.MatchString(c) {
			return Bundle{}, fmt.Errorf("column %q is not a column name", c)
		}
	}
	if !mccCode.MatchString(p.MCC) || p.PlanID == "" || p.Days < 1 || p.Days > MaxOutcomeDays {
		return Bundle{}, fmt.Errorf("a merchant warning needs a merchant code, a plan id and 1 to %d days", MaxOutcomeDays)
	}
	gaps := fmt.Sprintf(`SELECT DISTINCT CAST(%s AS STRING) AS subject, 'merchant_warning' AS field, 'paid at a merchant code with a high fraud share' AS reason,
  to_json(named_struct('mcc', %s, 'message', %s)) AS detail
FROM {{dataset}}
WHERE CAST(%s AS STRING) = %s AND %s >= (SELECT max(%s) FROM {{dataset}}) - INTERVAL %d DAYS
`, "`"+p.Card+"`", sqlText(p.MCC), sqlText(p.Message), "`"+p.MCCColumn+"`", sqlText(p.MCC), "`"+p.Time+"`", "`"+p.Time+"`", p.Days)
	spec := Spec{Program: "merchant-warning-" + strings.ReplaceAll(p.Dataset, "_", "-") + "-" + p.MCC, Dataset: p.Dataset, Gaps: "gaps.sql", Subject: p.Card,
		Actions: []Action{{Kind: "route", Mode: "webhook", Arguments: map[string]string{"mcc": p.MCC, "message": p.Message, "plan_id": p.PlanID}}},
		Choose:  DefaultChoose, Arbitration: Arbitration{Priority: DefaultPriority}, Holdout: MaxHoldout, Success: MetricOutcomeQuery,
		Schedule: ScheduleManual, Approve: "every_run",
		Outcome: &Outcome{SQL: fmt.Sprintf("SELECT CAST(%s AS STRING) AS subject, sum(CAST(%s AS INT)) = 0 AS succeeded FROM {{dataset}} GROUP BY 1",
			"`"+p.Card+"`", "`"+p.Label+"`"), WindowDays: p.Days}}
	return encodeBundle(spec, gaps)
}
