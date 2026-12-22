package main

import (
	"strings"
	"testing"
	"time"
)

func TestUnreadWordsSayOldDataEndsBeforeThePassedForecastDays(t *testing.T) {
	now := time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)
	old := []Unit{{At: "2016-06-03 01:00:00"}, {At: "2016-06-09 23:00:00"}}
	if got := unreadWords(old, now); !strings.Contains(got, "your data ends before them") {
		t.Fatalf("old forecast days read %q", got)
	}
	ahead := []Unit{{At: "2026-12-23 01:00:00"}}
	if got := unreadWords(ahead, now); !strings.HasPrefix(got, "No forecast day has passed yet") {
		t.Fatalf("days ahead read %q", got)
	}
}
