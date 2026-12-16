package appcall

import (
	"context"
	"errors"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

type memBuckets struct {
	items map[string]store.Bucket
	err   error
}

func (m *memBuckets) ReadBucket(_ context.Context, id string) (store.Bucket, error) {
	return m.items[id], m.err
}

func (m *memBuckets) WriteBucket(_ context.Context, id string, next, prev store.Bucket) (bool, error) {
	if m.items[id] != prev {
		return false, nil
	}
	next.Found = true
	m.items[id] = next
	return true, nil
}

func TestRefillTokensStaysWithinTheBurst(t *testing.T) {
	lim := app.RateLimit{PerSecond: 2, Burst: 3}
	at := time.Unix(100, 0)
	cases := []struct {
		name string
		b    store.Bucket
		now  time.Time
		want float64
	}{
		{"new bucket is full", store.Bucket{}, at, 3},
		{"half a second adds one", store.Bucket{Tokens: 0, UpdatedAt: at, Found: true}, at.Add(500 * time.Millisecond), 1},
		{"a long gap stops at the burst", store.Bucket{Tokens: 1, UpdatedAt: at, Found: true}, at.Add(time.Hour), 3},
		{"a clock step back adds nothing", store.Bucket{Tokens: 1, UpdatedAt: at, Found: true}, at.Add(-time.Second), 1},
	}
	for _, c := range cases {
		if got := refillTokens(c.b, lim, c.now); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
	if got := refillTokens(store.Bucket{}, app.RateLimit{PerSecond: 1}, at); got != 1 {
		t.Errorf("burst 0 still holds one token: %v", got)
	}
}

func TestCallsPerSecondNeverExceedRatePlusBurst(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		lim := app.RateLimit{PerSecond: float64(rapid.IntRange(1, 10).Draw(t, "perSecond")), Burst: rapid.IntRange(0, 10).Draw(t, "burst")}
		gaps := rapid.SliceOfN(rapid.IntRange(0, 400), 1, 200).Draw(t, "gapsMillis")
		buckets := &memBuckets{items: map[string]store.Bucket{}}
		now := time.Unix(1000, 0)
		var taken []time.Time
		for _, g := range gaps {
			now = now.Add(time.Duration(g) * time.Millisecond)
			ok, err := takeToken(context.Background(), buckets, "a#b", lim, now)
			if err != nil {
				t.Fatal(err)
			}
			if ok {
				taken = append(taken, now)
			}
		}
		limit := int(lim.PerSecond) + max(lim.Burst, 1)
		if n := countBusiestSecond(taken); n > limit {
			t.Fatalf("%d calls in one second, limit %d", n, limit)
		}
	})
}

func countBusiestSecond(taken []time.Time) int {
	busiest := 0
	for i := range taken {
		n := 0
		for j := i; j < len(taken) && taken[j].Sub(taken[i]) < time.Second; j++ {
			n++
		}
		busiest = max(busiest, n)
	}
	return busiest
}

func TestWaitForTokenDelaysInsteadOfFailing(t *testing.T) {
	now := time.Unix(100, 0)
	buckets := &memBuckets{items: map[string]store.Bucket{"slack-ask#slack": {Tokens: 0, UpdatedAt: now, Found: true}}}
	var waits []time.Duration
	deps := Deps{Buckets: buckets, Now: func() time.Time { return now }, Sleep: func(_ context.Context, d time.Duration) error {
		waits = append(waits, d)
		now = now.Add(d)
		return nil
	}}
	delayed, err := waitForToken(context.Background(), deps, "slack-ask#slack", &app.RateLimit{PerSecond: 4, Burst: 1})
	if err != nil || !delayed || len(waits) != 1 || waits[0] != 250*time.Millisecond {
		t.Fatalf("delayed %v waits %v err %v", delayed, waits, err)
	}
	if delayed, err := waitForToken(context.Background(), deps, "x", nil); delayed || err != nil {
		t.Fatal("no limit means no wait")
	}
	deps.Buckets = &memBuckets{err: errors.New("down")}
	if _, err := waitForToken(context.Background(), deps, "x", &app.RateLimit{PerSecond: 1}); err == nil {
		t.Fatal("bucket error hidden")
	}
	deps.Buckets = buckets
	deps.Sleep = func(context.Context, time.Duration) error { return context.Canceled }
	if _, err := waitForToken(context.Background(), deps, "slack-ask#slack", &app.RateLimit{PerSecond: 1}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel %v", err)
	}
}

func TestExecuteAppActionsCountsActionsOverTheRateLimit(t *testing.T) {
	acts, ev, inv := newActions(), &events{}, &appFake{replies: []string{`{"status":"sent"}`}}
	deps := newDeps(acts, inv, ev)
	deps.Buckets = &memBuckets{items: map[string]store.Bucket{"slack-ask#slack": {Tokens: 0, UpdatedAt: time.Unix(0, 0), Found: true}}}
	clock := time.Unix(0, 0)
	deps.Now = func() time.Time { return clock }
	deps.Sleep = func(_ context.Context, d time.Duration) error { clock = clock.Add(d); return nil }
	call := slackCall
	call.Limit = &app.RateLimit{PerSecond: 1, Burst: 1}
	sum, err := ExecuteAppActions(context.Background(), deps, run, call)
	if err != nil || sum.Executed != 1 || sum.Delayed != 1 || !acts.items["a1"].RateLimited {
		t.Fatalf("sum %+v item %+v err %v", sum, acts.items["a1"], err)
	}
}
