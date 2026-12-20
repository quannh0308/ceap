package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/quannh0308/ceap/services/internal/understand/writeup"
)

const (
	costCachePrefix = "costcache#"
	costCacheSK     = "latest"
	costCacheTTL    = 3 * time.Hour
)

// costBlobs is the part of the blob store the cost cache uses.
type costBlobs interface {
	GetBlob(ctx context.Context, pk, sk string) ([]byte, bool, error)
	PutBlob(ctx context.Context, pk, sk string, body []byte, now time.Time) error
}

type cachedCost struct {
	At   time.Time    `json:"at"`
	Cost writeup.Cost `json:"cost"`
}

// costCache keeps a family's cost for three hours, because the cost book lists Glue job runs and takes seconds on a
// busy family; the hourly sweep reads the brief after its rebuild and so keeps it fresh. A cache that cannot be read or
// written falls back to the book.
type costCache struct {
	Book  writeup.CostReader
	Blobs costBlobs
}

func (c costCache) ReadCost(ctx context.Context, family string, now time.Time) (writeup.Cost, error) {
	if body, found, err := c.Blobs.GetBlob(ctx, costCachePrefix+family, costCacheSK); err == nil && found {
		var v cachedCost
		if json.Unmarshal(body, &v) == nil && now.Sub(v.At) < costCacheTTL && !v.At.After(now) {
			return v.Cost, nil
		}
	}
	cost, err := c.Book.ReadCost(ctx, family, now)
	if err != nil {
		return cost, err
	}
	if body, merr := json.Marshal(cachedCost{At: now, Cost: cost}); merr == nil {
		if perr := c.Blobs.PutBlob(ctx, costCachePrefix+family, costCacheSK, body, now); perr != nil {
			slog.WarnContext(ctx, "keeping the brief's cost failed", "family", family, "error", perr)
		}
	}
	return cost, nil
}
