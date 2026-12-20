package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/prove/readout"
)

const readoutCachePrefix = "READOUT#"

type TableStamper interface {
	StampTables(ctx context.Context, tables []string) (string, error)
}

type cachedReadout struct {
	Key     string      `json:"key"`
	Readout gen.Readout `json:"readout"`
}

type readoutInputs struct {
	Program string         `json:"program"`
	Version int            `json:"version"`
	Window  readout.Window `json:"window"`
	Extras  readout.Extras `json:"extras"`
	Tables  string         `json:"tables"`
	Runs    []string       `json:"runs"`
	Queries string         `json:"queries"`
}

func (s *Server) keyReadout(ctx context.Context, in readoutInputs) string {
	if s.deps.Readouts.Stamps == nil || s.deps.Home.Blobs == nil {
		return ""
	}
	tables, err := s.deps.Readouts.Stamps.StampTables(ctx, readout.ReadTables)
	if err != nil {
		return ""
	}
	in.Tables, in.Queries = tables, readout.Queries
	if s.deps.Catalog != nil {
		runs, err := s.deps.Catalog.ListProgramRuns(ctx, in.Program, readoutRunLimit)
		if err != nil {
			return ""
		}
		for i := range runs {
			in.Runs = append(in.Runs, runs[i].RunID+":"+runs[i].Mode+":"+runs[i].Status)
		}
	}
	body, err := json.Marshal(in)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

func readoutSlot(w readout.Window) string {
	return w.From + ":" + w.To + ":" + strconv.Itoa(w.Version)
}

func (s *Server) readCachedReadout(ctx context.Context, program string, w readout.Window, key string) (gen.Readout, bool) {
	if key == "" {
		return gen.Readout{}, false
	}
	body, found, err := s.deps.Home.Blobs.GetBlob(ctx, readoutCachePrefix+program, readoutSlot(w))
	if err != nil || !found {
		return gen.Readout{}, false
	}
	var c cachedReadout
	if json.Unmarshal(body, &c) != nil || c.Key != key {
		return gen.Readout{}, false
	}
	return c.Readout, true
}

func (s *Server) writeCachedReadout(ctx context.Context, program string, w readout.Window, key string, out gen.Readout) error {
	if key == "" || out.Live != nil {
		return nil
	}
	body, err := json.Marshal(cachedReadout{Key: key, Readout: out})
	if err != nil {
		return fmt.Errorf("encode the readout of %s: %w", program, err)
	}
	return s.deps.Home.Blobs.PutBlob(ctx, readoutCachePrefix+program, readoutSlot(w), body, s.deps.Now())
}
