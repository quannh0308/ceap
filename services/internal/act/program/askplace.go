package program

import (
	"errors"
	"fmt"
	"math"
	"strings"
)

const (
	NoContactRoute   = "Needs a contact route: connect your app's push route."
	PlaceAskWho      = "app users in the chosen zones and hours"
	PlaceAskChannel  = "webhook"
	RidesNotReached  = "rides expected, not people reached"
	NoAnswersYet     = "No message delivered yet: answers per message delivered come from your route's own counts."
	placeAskReason   = "place_hour"
	placeAskArgZones = "zones"
	placeAskArgHeld  = "held"
	placeAskArgHours = "hours"
	placeAskArgText  = "message"
)

// PlaceAskPlan is an ask by place and hour for data with no person key: the treated zones with one matched held-out
// zone each, the hours, the message app users see and the expected rides that size the audience.
type PlaceAskPlan struct {
	Dataset, Place, PlanID, Message string
	Treated, Held                   []string
	Hours                           []int
	ExpectedRides                   float64
	FeePolicy                       bool
}

// PlaceAskBundle is the program of an ask by place and hour: one ask action in mode place_hour that the route executor
// delivers through the owner's contact route, gaps rows that fix each pair's arms, a 50% holdout, a manual schedule and
// a person's approval on every run. Its result is answers per message delivered.
func PlaceAskBundle(p PlaceAskPlan) (Bundle, error) {
	if err := checkPairs(p.Treated, p.Held, p.Hours); err != nil {
		return Bundle{}, err
	}
	if strings.TrimSpace(p.Message) == "" || p.PlanID == "" {
		return Bundle{}, errors.New("an ask by place and hour needs a plan id and a message")
	}
	if err := CheckRiderText(p.Message, p.FeePolicy); err != nil {
		return Bundle{}, err
	}
	if !columnName.MatchString(p.Place) {
		return Bundle{}, fmt.Errorf("column %q is not a column name", p.Place)
	}
	args := map[string]string{placeAskArgZones: strings.Join(p.Treated, ","), placeAskArgHeld: strings.Join(p.Held, ","),
		placeAskArgHours: joinHours(p.Hours), placeAskArgText: p.Message, "plan_id": p.PlanID, "audience": AudienceText(p.ExpectedRides)}
	spec := Spec{Program: "ask-place-" + strings.ReplaceAll(p.Dataset, "_", "-"), Dataset: p.Dataset, Gaps: "gaps.sql", Subject: p.Place,
		Actions: []Action{{Kind: "ask", Mode: AskModePlaceHour, Who: PlaceAskWho, Channel: PlaceAskChannel, Arguments: args}},
		Choose:  DefaultChoose, Arbitration: Arbitration{Priority: DefaultPriority}, Holdout: MaxHoldout, Success: "answered",
		Schedule: ScheduleManual, Approve: "every_run"}
	return encodeBundle(spec, pairGaps(p.Place, placeAskReason, p.Treated, p.Held, p.Hours))
}

// AudienceText sizes the audience from the forecast as expected rides; it never counts people.
func AudienceText(rides float64) string {
	if rides <= 0 || math.IsNaN(rides) || math.IsInf(rides, 0) {
		return "no rides expected in these zone-hours"
	}
	return "about " + groupDigits(int64(math.Round(rides))) + " " + RidesNotReached
}

func groupDigits(n int64) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// IsPlaceAsk is whether an action is an ask by place and hour, which needs no person key.
func IsPlaceAsk(a Action) bool { return a.Kind == "ask" && a.Mode == AskModePlaceHour }

// HasPlaceAsk is whether a program's ask is by place and hour.
func HasPlaceAsk(s Spec) bool {
	for i := range s.Actions {
		if IsPlaceAsk(s.Actions[i]) {
			return true
		}
	}
	return false
}

// CheckPlaceAsk lists what an ask by place and hour misses: its zones, matched held-out zones and hours, and a message
// that passes the fee-word check. A program spec names no fee policy, so the check is the strict one.
func CheckPlaceAsk(path string, a Action) []Problem {
	var out []Problem
	for _, k := range []string{placeAskArgZones, placeAskArgHeld, placeAskArgHours, placeAskArgText} {
		if strings.TrimSpace(a.Arguments[k]) == "" {
			out = append(out, Problem{Path: path + ".arguments." + k, Message: "is required for an ask by place and hour"})
		}
	}
	if len(out) > 0 {
		return out
	}
	hours, err := splitHours(a.Arguments[placeAskArgHours])
	if err == nil {
		err = checkPairs(strings.Split(a.Arguments[placeAskArgZones], ","), strings.Split(a.Arguments[placeAskArgHeld], ","), hours)
	}
	if err != nil {
		out = append(out, Problem{Path: path + ".arguments", Message: err.Error()})
	}
	if err := CheckRiderText(a.Arguments[placeAskArgText], false); err != nil {
		out = append(out, Problem{Path: path + ".arguments." + placeAskArgText, Message: err.Error()})
	}
	return out
}

func splitHours(s string) ([]int, error) {
	var out []int
	for _, p := range strings.Split(s, ",") {
		var h int
		if _, err := fmt.Sscanf(strings.TrimSpace(p), "%d", &h); err != nil {
			return nil, fmt.Errorf("hour %q is not a number", p)
		}
		out = append(out, h)
	}
	return out, nil
}

// AnswerRate is the result of an ask by place and hour: answers per message delivered, from the route's own sent and
// answered counts.
type AnswerRate struct {
	Delivered int     `json:"delivered"`
	Answered  int     `json:"answered"`
	Rate      float64 `json:"rate"`
	Text      string  `json:"text"`
}

// ReadAnswers reads the route's counts; a route that reports more answers than messages is refused, since its counts
// cannot both be right.
func ReadAnswers(delivered, answered int) (AnswerRate, error) {
	switch {
	case delivered < 0 || answered < 0 || answered > delivered:
		return AnswerRate{}, fmt.Errorf("the route reported %d answers for %d messages delivered", answered, delivered)
	case delivered == 0:
		return AnswerRate{Text: NoAnswersYet}, nil
	}
	rate := float64(answered) / float64(delivered)
	return AnswerRate{Delivered: delivered, Answered: answered, Rate: rate,
		Text: fmt.Sprintf("%.1f answers per 100 messages delivered (%d of %d, from your route's own counts).", 100*rate, answered, delivered)}, nil
}
