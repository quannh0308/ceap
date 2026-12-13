package program

import (
	"testing"
	"time"
)

func TestScheduleExpression(t *testing.T) {
	cases := []struct {
		in, want string
		ok       bool
	}{
		{"daily 06:30", "cron(30 06 * * ? *)", true},
		{"weekly(MON) 06:00", "cron(00 06 ? * MON *)", true},
		{"weekly(XYZ) 06:00", "", false},
		{"daily 25:00", "", false},
		{"hourly", "", false},
	}
	for _, c := range cases {
		got, ok := ScheduleExpression(c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("ScheduleExpression(%q) = %q, %v; want %q, %v", c.in, got, ok, c.want, c.ok)
		}
	}
}

func TestNextRun(t *testing.T) {
	now := time.Date(2026, 12, 13, 20, 0, 0, 0, time.UTC)
	cases := []struct {
		in   string
		want time.Time
		ok   bool
	}{
		{"daily 06:00", time.Date(2026, 12, 14, 6, 0, 0, 0, time.UTC), true},
		{"daily 21:15", time.Date(2026, 12, 13, 21, 15, 0, 0, time.UTC), true},
		{"weekly(MON) 06:00", time.Date(2026, 12, 14, 6, 0, 0, 0, time.UTC), true},
		{"weekly(SUN) 19:00", time.Date(2026, 12, 20, 19, 0, 0, 0, time.UTC), true},
		{"manual", time.Time{}, false},
	}
	for _, c := range cases {
		got, ok := NextRun(c.in, now)
		if !got.Equal(c.want) || ok != c.ok {
			t.Errorf("NextRun(%q) = %v, %v; want %v, %v", c.in, got, ok, c.want, c.ok)
		}
	}
}

func TestCheckScheduleAndHandOff(t *testing.T) {
	days := 0
	cases := []struct {
		name string
		spec Spec
		want []string
	}{
		{"valid", Spec{Schedule: "weekly(MON) 06:00", Approve: "every_run", Actions: []Action{{Kind: "hand_off", To: "s3", Format: "jsonl", Suggested: "win_back_offer"}}}, nil},
		{"manual", Spec{Schedule: "manual"}, nil},
		{"bad", Spec{Schedule: "every day", Approve: "never", Receipts: &Receipts{WindowDays: days}, Actions: []Action{{Kind: "hand_off", To: "ftp", Format: "xml"}}},
			[]string{"actions[0].format", "actions[0].suggested", "actions[0].to", "approve", "receipts.window_days", "schedule"}},
	}
	for _, c := range cases {
		var r report
		checkSchedule(&r, c.spec)
		for i, a := range c.spec.Actions {
			checkHandOff(&r, "actions["+string(rune('0'+i))+"]", a)
		}
		got := map[string]bool{}
		for _, p := range sortProblems(r.problems) {
			got[p.Path] = true
		}
		if len(got) != len(c.want) {
			t.Errorf("%s: problems %v, want %v", c.name, r.problems, c.want)
		}
		for _, w := range c.want {
			if !got[w] {
				t.Errorf("%s: missing problem at %s", c.name, w)
			}
		}
	}
}

func TestReceiptDays(t *testing.T) {
	if ReceiptDays(Spec{}) != DefaultReceiptDays || ReceiptDays(Spec{Receipts: &Receipts{WindowDays: 5}}) != 5 {
		t.Fatal("receipt window default or override is wrong")
	}
}

func TestCheckOutcome(t *testing.T) {
	cases := []struct {
		spec Spec
		want string
	}{
		{Spec{Success: MetricOutcomeQuery, Outcome: &Outcome{SQL: "SELECT 1", WindowDays: 30}}, ""},
		{Spec{Success: MetricOutcomeQuery}, "outcome.sql"},
		{Spec{Success: "answered", Outcome: &Outcome{SQL: "x", WindowDays: 400}}, "outcome.window_days"},
	}
	for _, c := range cases {
		var r report
		checkOutcome(&r, c.spec)
		got := ""
		if len(r.problems) > 0 {
			got = r.problems[0].Path
		}
		if got != c.want {
			t.Errorf("checkOutcome(%+v) = %q, want %q", c.spec, got, c.want)
		}
	}
}
