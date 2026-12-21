package appcall

import (
	"context"
	"fmt"
	"time"

	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

const takeTries = 5

type BucketStore interface {
	ReadBucket(ctx context.Context, id string) (store.Bucket, error)
	WriteBucket(ctx context.Context, id string, next, prev store.Bucket) (bool, error)
}

func BucketID(appID, name string) string {
	return appID + "#" + name
}

func refillTokens(b store.Bucket, lim app.RateLimit, now time.Time) float64 {
	capacity := float64(max(lim.Burst, 1))
	if !b.Found {
		return capacity
	}
	elapsed := now.Sub(b.UpdatedAt).Seconds()
	return min(capacity, b.Tokens+max(elapsed, 0)*lim.PerSecond)
}

func takeToken(ctx context.Context, buckets BucketStore, id string, lim app.RateLimit, now time.Time) (bool, error) {
	for range takeTries {
		b, err := buckets.ReadBucket(ctx, id)
		if err != nil {
			return false, err
		}
		tokens := refillTokens(b, lim, now)
		if tokens < 1 {
			return false, nil
		}
		won, err := buckets.WriteBucket(ctx, id, store.Bucket{Tokens: tokens - 1, UpdatedAt: now}, b)
		if err != nil || won {
			return won, err
		}
	}
	return false, nil
}

func waitForToken(ctx context.Context, deps Deps, id string, lim *app.RateLimit) (delayed bool, err error) {
	if lim == nil || deps.Buckets == nil {
		return false, nil
	}
	wait := time.Duration(float64(time.Second) / lim.PerSecond)
	for {
		ok, err := takeToken(ctx, deps.Buckets, id, *lim, deps.Now())
		if err != nil {
			return delayed, fmt.Errorf("take a token from %s: %w", id, err)
		}
		if ok {
			return delayed, nil
		}
		delayed = true
		if err := deps.Sleep(ctx, wait); err != nil {
			return delayed, fmt.Errorf("wait for a token from %s: %w", id, err)
		}
	}
}

// TakeToken takes one token from a bucket when one is there; a model recipe's send paces its batches with it.
func TakeToken(ctx context.Context, buckets BucketStore, id string, lim app.RateLimit, now time.Time) (bool, error) {
	return takeToken(ctx, buckets, id, lim, now)
}
