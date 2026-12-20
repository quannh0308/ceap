package api

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"sync/atomic"
	"testing"

	"github.com/quannh0308/ceap/services/internal/prove/readout"
)

type countedQueries struct {
	cannedQueries
	calls *atomic.Int32
}

func (c countedQueries) RunQuery(ctx context.Context, sql string, params []string) ([]readout.Row, error) {
	c.calls.Add(1)
	return c.cannedQueries.RunQuery(ctx, sql, params)
}

type fixedStamps struct {
	stamp *string
	err   error
}

func (f fixedStamps) StampTables(context.Context, []string) (string, error) { return *f.stamp, f.err }

func TestGetProgramReadoutReusesItsNumbersUntilATableCommits(t *testing.T) {
	calls := &atomic.Int32{}
	stamp := "outcomes=1"
	deps := readoutDeps(t, cannedQueries{}, cannedExtras{})
	deps.Readouts.Queries = countedQueries{calls: calls}
	deps.Readouts.Stamps = fixedStamps{stamp: &stamp}
	deps.Home.Blobs = &memBlobs{items: map[string][]byte{}}
	path := "/programs/review-request/readout?from=2026-11-11&to=2026-12-08"
	_, first := serve(t, deps, http.MethodGet, path, "")
	ran := calls.Load()
	code, again := serve(t, deps, http.MethodGet, path, "")
	if code != http.StatusOK || calls.Load() != ran || !reflect.DeepEqual(first, again) {
		t.Fatalf("code %d, queries %d then %d, same %v", code, ran, calls.Load(), reflect.DeepEqual(first, again))
	}
	stamp = "outcomes=2"
	serve(t, deps, http.MethodGet, path, "")
	if calls.Load() != 2*ran {
		t.Fatalf("a new commit must read again: %d queries", calls.Load())
	}
	deps.Readouts.Stamps = fixedStamps{stamp: &stamp, err: errors.New("no catalog")}
	if code, _ := serve(t, deps, http.MethodGet, path, ""); code != http.StatusOK || calls.Load() != 3*ran {
		t.Fatalf("an unreadable commit must read again: code %d, %d queries", code, calls.Load())
	}
}
