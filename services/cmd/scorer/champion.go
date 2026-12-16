package main

import (
	"context"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/quannh0308/ceap/services/internal/models/registry"
)

const ReloadEvery = 60 * time.Second

type ChampionReader interface {
	GetChampion(ctx context.Context, name string) (registry.Version, bool, error)
}

type ArtifactLoader interface {
	OpenArtifact(ctx context.Context, key string) (io.ReadCloser, error)
}

type Metrics interface {
	CountLoadFailure(ctx context.Context, name string)
}

type ChampionCache struct {
	Registry ChampionReader
	Loader   ArtifactLoader
	Metrics  Metrics
	Now      func() time.Time

	mu      sync.Mutex
	entries map[string]*cachedChampion
}

type cachedChampion struct {
	ensemble  *registry.Ensemble
	version   int
	checkedAt time.Time
}

func TreesKey(name string, version int) string {
	return fmt.Sprintf("models/%s/%d/trees.json", name, version)
}

func (c *ChampionCache) Read(ctx context.Context, name string) (*registry.Ensemble, int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = map[string]*cachedChampion{}
	}
	entry := c.entries[name]
	if entry == nil {
		entry = &cachedChampion{}
		c.entries[name] = entry
	}
	now := c.Now()
	if entry.ensemble != nil && now.Sub(entry.checkedAt) < ReloadEvery {
		return entry.ensemble, entry.version, nil
	}
	err := entry.reload(ctx, c, name)
	if err != nil {
		c.Metrics.CountLoadFailure(ctx, name)
	}
	if entry.ensemble == nil {
		return nil, 0, err
	}
	entry.checkedAt = now
	return entry.ensemble, entry.version, nil
}

func (c *ChampionCache) Drop(name string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.entries, name)
}

func (e *cachedChampion) reload(ctx context.Context, c *ChampionCache, name string) error {
	v, found, err := c.Registry.GetChampion(ctx, name)
	if err != nil {
		return fmt.Errorf("read champion of %s: %w", name, err)
	}
	if !found {
		return fmt.Errorf("model %s has no champion: %w", name, registry.ErrModelNotFound)
	}
	if e.ensemble != nil && v.Version == e.version {
		return nil
	}
	r, err := c.Loader.OpenArtifact(ctx, TreesKey(name, v.Version))
	if err != nil {
		return fmt.Errorf("open trees of %s version %d: %w", name, v.Version, err)
	}
	defer r.Close()
	loaded, err := registry.LoadEnsemble(r)
	if err != nil {
		return fmt.Errorf("load trees of %s version %d: %w", name, v.Version, err)
	}
	e.ensemble, e.version = loaded, v.Version
	return nil
}
