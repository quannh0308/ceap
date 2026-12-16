package arbiter

import (
	"context"
	"fmt"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/quannh0308/ceap/services/internal/platform/store"
)

var shareHour = time.Date(2026, 12, 13, 9, 30, 0, 0, time.UTC)

func emailOnly(limit int) ChannelLimits {
	return func(channel string) int {
		if channel == "email" {
			return limit
		}
		return 0
	}
}

func TestChannelShareKey(t *testing.T) {
	cases := []struct {
		name   string
		hourly int
		share  float64
		cap    int
	}{
		{"half", 3600, 0.5, 1800},
		{"rounds down", 5, 0.5, 2},
		{"never zero", 1, 0.5, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			k := ChannelShareKey("catalog-fill", "email", shareHour, c.hourly, c.share)
			if k.PK != "BUDGET#catalog-fill#channel:email:09" || k.Cap != c.cap || !IsChannelShare(k.PK) {
				t.Fatalf("key %+v", k)
			}
		})
	}
	if ShareKeys(emailOnly(10), "p", "webhook", shareHour, 0.5) != nil || len(ShareKeys(emailOnly(10), "p", "email", shareHour, 0.5)) != 1 {
		t.Fatal("only channels with a limit get a share key")
	}
}

func TestAFullChannelShareDefersWithItsReason(t *testing.T) {
	s := newMemBudgets()
	var asks []Pending
	for i := range 3 {
		p := buildPending(fmt.Sprintf("a%d", i), fmt.Sprintf("p%d", i), "big", 10, 1, map[string]float64{"asks_per_person_per_day": 1})
		p.Shares = ShareKeys(emailOnly(4), "big", "email", shareHour, 0.5)
		asks = append(asks, p)
	}
	got, err := ArbitrateBatch(context.Background(), s, "2026-12-13", asks)
	if err != nil {
		t.Fatal(err)
	}
	if got[2].Status != store.StatusDeferred || got[2].Full != ReasonChannelShare {
		t.Fatalf("decisions %+v", got)
	}
}

func TestNoProgramTakesMoreThanItsShareOfAChannel(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		limit := rapid.IntRange(1, 40).Draw(t, "hourly")
		share := rapid.Float64Range(0.1, 1).Draw(t, "share")
		s := newMemBudgets()
		var asks []Pending
		for i := range rapid.IntRange(0, 120).Draw(t, "asks") {
			prog := rapid.SampledFrom([]string{"a", "b", "c"}).Draw(t, "program")
			p := buildPending(fmt.Sprintf("x%d", i), fmt.Sprintf("p%d", i), prog, rapid.IntRange(0, 50).Draw(t, "priority"), 1, map[string]float64{"asks_per_person_per_day": 1})
			p.Shares = ShareKeys(emailOnly(limit), prog, "email", shareHour, share)
			asks = append(asks, p)
		}
		if _, err := ArbitrateBatch(context.Background(), s, "2026-12-13", asks); err != nil {
			t.Fatal(err)
		}
		for _, prog := range []string{"a", "b", "c"} {
			k := ChannelShareKey(prog, "email", shareHour, limit, share)
			if s.used[k.PK+"2026-12-13"] > k.Cap {
				t.Fatalf("program %s used %d of the channel, share cap %d", prog, s.used[k.PK+"2026-12-13"], k.Cap)
			}
		}
	})
}
