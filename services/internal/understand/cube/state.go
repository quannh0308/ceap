package cube

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"time"
)

const (
	StatusBuilding = "building"
	StatusBuilt    = "built"
	StatusFailed   = "failed"
	StatusSkipped  = "skipped"
	StatePrefix    = "CUBE#"
	// RebuildAfter is how long a "Build again" waits on a cube still building before it may start one more.
	RebuildAfter = 3 * time.Hour
)

// Blobs is the state table as the cube reads and writes it.
type Blobs interface {
	PutBlob(ctx context.Context, pk, sk string, body []byte, at time.Time) error
	GetBlob(ctx context.Context, pk, sk string) (body []byte, found bool, err error)
}

// Repeats says that append partitions of a log repeat one window.
type Repeats struct {
	Copies int      `json:"copies"`
	Days   float64  `json:"days"`
	Parts  []string `json:"parts"`
}

// State is what the cube step left for one version: built with its totals, or not built with the reason.
type State struct {
	Status    string           `json:"status"`
	Reason    string           `json:"reason,omitempty"`
	Version   int              `json:"version"`
	Shape     string           `json:"shape,omitempty"`
	Rows      int64            `json:"rows,omitempty"`
	Expected  int64            `json:"expected,omitempty"`
	CleanRows int64            `json:"cleanRows,omitempty"`
	Cells     int64            `json:"cells,omitempty"`
	Rules     map[string]int64 `json:"rules,omitempty"`
	Repeats   *Repeats         `json:"repeats,omitempty"`
	Seconds   float64          `json:"seconds,omitempty"`
	At        string           `json:"at,omitempty"`
	Started   time.Time        `json:"started,omitzero"`
	// TimeFrom is the linked date the build read as each row's time, as table.column, empty when it read the row's own.
	TimeFrom string `json:"timeFrom,omitempty"`
	// PlaceIDs is "whole" when the build wrote each place id as a whole number, as the zone lookup keys it.
	PlaceIDs string `json:"placeIds,omitempty"`
}

// ReadsTimeOf is whether the built cube read its rows' time where the plan reads it now: a plan that took a linked
// date since, such as order lines on their order's purchase date, needs the cube built again.
func (s State) ReadsTimeOf(p Plan) bool {
	want := ""
	if p.TimeFrom != nil {
		want = p.TimeFrom.Dataset + "." + p.TimeFrom.Column
	}
	return s.TimeFrom == want
}

func stateKey(id string, version int) (pk, sk string) {
	return StatePrefix + id, fmt.Sprintf("VERSION#%06d", version)
}

// ReadState reads the cube state of a version; ok is false when no cube step ran.
func ReadState(ctx context.Context, b Blobs, id string, version int) (State, bool, error) {
	pk, sk := stateKey(id, version)
	body, ok, err := b.GetBlob(ctx, pk, sk)
	if err != nil || !ok {
		return State{}, false, err
	}
	var s State
	if err := json.Unmarshal(body, &s); err != nil {
		return State{}, false, fmt.Errorf("decode the cube state of %s: %w", id, err)
	}
	s.Version = version
	return s, true, nil
}

// MarkBuilding records that a cube build started now.
func MarkBuilding(ctx context.Context, b Blobs, id string, version int, now time.Time) error {
	pk, sk := stateKey(id, version)
	body, err := json.Marshal(State{Status: StatusBuilding, Version: version, Started: now})
	if err != nil {
		return fmt.Errorf("encode the cube state of %s: %w", id, err)
	}
	return b.PutBlob(ctx, pk, sk, body, now)
}

// Running is whether a build started less than RebuildAfter ago and has not ended.
func (s State) Running(now time.Time) bool {
	return s.Status == StatusBuilding && now.Sub(s.Started) < RebuildAfter
}

// Sizing is how the stage sizes a Glue job that reads a table's rows, as the ingest workflow does.
type Sizing struct {
	MaxWorkers          int     `json:"maxWorkers"`
	RowsPerWorkerSecond float64 `json:"rowsPerWorkerSecond"`
	TargetHours         float64 `json:"targetHours"`
}

// Size is the workers and the timeout in minutes for a table of these rows: clamp(rows / per-worker, 2, max) workers
// and twice the estimated time, at least 30 minutes.
func (z Sizing) Size(rows int64) (workers, minutes int) {
	if z.RowsPerWorkerSecond <= 0 || z.TargetHours <= 0 {
		return 2, 30
	}
	perWorker := z.RowsPerWorkerSecond * z.TargetHours * 3600
	workers = max(2, min(max(z.MaxWorkers, 2), int(math.Ceil(float64(rows)/perWorker))))
	hours := float64(rows)/(float64(workers)*z.RowsPerWorkerSecond*3600) + 0.1
	return workers, max(30, int(math.Ceil(hours*120)))
}

// MarkFailed records that the cube of a version was not built, and why.
func MarkFailed(ctx context.Context, b Blobs, id string, version int, reason string, now time.Time) error {
	pk, sk := stateKey(id, version)
	body, err := json.Marshal(State{Status: StatusFailed, Reason: reason, Version: version, At: now.UTC().Format(time.RFC3339)})
	if err != nil {
		return fmt.Errorf("encode the cube state of %s: %w", id, err)
	}
	return b.PutBlob(ctx, pk, sk, body, now)
}
