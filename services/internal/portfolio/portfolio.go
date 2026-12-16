// Package portfolio lists every model with a verdict sentence, what it drives and what is at stake per week.
package portfolio

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/quannh0308/ceap/services/internal/brain"
	"github.com/quannh0308/ceap/services/internal/home"
	"github.com/quannh0308/ceap/services/internal/pin"
)

const (
	PathLearned    = "learned"
	PathProgram    = "program"
	NotMonitored   = "not_monitored"
	Attention      = "attention"
	GainBar        = 0.10
	DefaultWindow  = 7
	WatchWindow    = home.OpenDays
	DaysInWeek     = 7
	noActionReason = "None: no action uses it"
)

type Drive struct {
	ID, Title, State, Blocked string
}

type AtStake struct {
	Value *float64
	Unit  string
	Pin   string
	Text  string
}

type Trust struct {
	Trusted bool
	Flags   []string
}

type Health struct {
	State, Reason string
}

// Row is one model of the portfolio.
type Row struct {
	Ref, Name, Path, Family, Program string
	Version                          int
	Outcome, Verdict, Decider        string
	Drives                           []Drive
	AtStake                          AtStake
	Trust                            Trust
	Health                           Health
	Link                             string
}

// Pinner writes the at-stake pins.
type Pinner interface {
	Job(ctx context.Context, label, job, runID, output string, reads []pin.Read, params map[string]string, value float64) (pin.Pin, error)
	Derived(ctx context.Context, label, formula string, inputs []string, value float64) (pin.Pin, error)
}

type trustCheck struct {
	Name   string `json:"name"`
	Passed bool   `json:"passed"`
	Detail string `json:"detail"`
}

// FailedChecks reads the label checks a model version failed from its stored trust record.
func FailedChecks(raw json.RawMessage) []string {
	var t struct {
		Checks []trustCheck `json:"checks"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &t) != nil {
		return nil
	}
	out := []string{}
	for _, c := range t.Checks {
		if !c.Passed {
			out = append(out, c.Name+": "+c.Detail)
		}
	}
	return out
}

// Sort puts the rows with the most at stake first, then by name.
func Sort(rows []Row) {
	slices.SortStableFunc(rows, func(a, b Row) int {
		return cmp.Or(cmp.Compare(stakeOf(b), stakeOf(a)), cmp.Compare(a.Ref, b.Ref))
	})
}

func stakeOf(r Row) float64 {
	if r.AtStake.Value == nil {
		return -1
	}
	return *r.AtStake.Value
}

// WindowDays is the span of days an action's expected outcomes cover: the open orders of the watch, else one weekly run.
func WindowDays(a *home.Action) int {
	if a.ID == home.ActionWatchLate {
		return WatchWindow
	}
	return DefaultWindow
}

// Blocked says why an action reaches no one now, or "".
func Blocked(a *home.Action) string {
	switch {
	case a.Blocked != "":
		return a.Blocked
	case a.Note == home.TestRun:
		return "no contact column, so it runs as a test and reaches no one"
	}
	return ""
}

func usesModel(a *home.Action, m *brain.Model) bool {
	return a.Model != "" && (a.Model == fmt.Sprintf("%s@%d", m.Name, m.Version) || a.Model == "rule: "+brain.RuleOf(m.Name))
}

func percentText(v float64) string {
	return fmt.Sprintf("%.1f%%", 100*math.Abs(v))
}

func perWeekText(v float64, unit string) string {
	return fmt.Sprintf("about %s %s a week", strings.TrimSuffix(fmt.Sprintf("%.1f", v), ".0"), unit)
}
