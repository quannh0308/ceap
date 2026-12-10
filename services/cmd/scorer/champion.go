package main

import (
	"context"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/quannh0308/ceap/services/internal/model"
)

const ReloadEvery = 60 * time.Second

type ChampionReader interface {
	GetChampion(ctx context.Context, name string) (model.Version, bool, error)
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

	mu        sync.Mutex
	ensemble  *model.Ensemble
	version   int
	checkedAt time.Time
}

func TreesKey(name string, version int) string {
	return fmt.Sprintf("models/%s/%d/trees.json", name, version)
}

func (c *ChampionCache) Read(ctx context.Context, name string) (*model.Ensemble, int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.Now()
	if c.ensemble != nil && now.Sub(c.checkedAt) < ReloadEvery {
		return c.ensemble, c.version, nil
	}
	err := c.reload(ctx, name)
	if err != nil {
		c.Metrics.CountLoadFailure(ctx, name)
	}
	if c.ensemble == nil {
		return nil, 0, err
	}
	c.checkedAt = now
	return c.ensemble, c.version, nil
}

func (c *ChampionCache) reload(ctx context.Context, name string) error {
	v, found, err := c.Registry.GetChampion(ctx, name)
	if err != nil {
		return fmt.Errorf("read champion of %s: %w", name, err)
	}
	if !found {
		return fmt.Errorf("model %s has no champion: %w", name, model.ErrModelNotFound)
	}
	if c.ensemble != nil && v.Version == c.version {
		return nil
	}
	r, err := c.Loader.OpenArtifact(ctx, TreesKey(name, v.Version))
	if err != nil {
		return fmt.Errorf("open trees of %s version %d: %w", name, v.Version, err)
	}
	defer r.Close()
	e, err := model.LoadEnsemble(r)
	if err != nil {
		return fmt.Errorf("load trees of %s version %d: %w", name, v.Version, err)
	}
	c.ensemble, c.version = e, v.Version
	return nil
}
