// Package writeup writes CEAP's brief of a family: code picks the stored facts and writes every number and
// direction, Bedrock writes only the words that link them. This file is the integrator's contract between the lanes:
// the composer (lane A) reads the built snapshot (lane B) and the runs snapshot and cost (lane C) through it.
package writeup

import (
	"context"
	"time"
)

const (
	BuiltPrefix   = "BUILT#"
	RunsPrefix    = "RUNS#"
	WriteupPrefix = "WRITEUP#"
	CostPrefix    = "COST#"
	SnapshotSK    = "SNAPSHOT"
	LatestSK      = "LATEST"
	StagePK       = "_stage"
	AccuracyClose = "close"
	AccuracyRough = "rough"
	SourceLedger  = "ledger"
	SourceJobRuns = "glue_job_runs"
)

// Built is what CEAP built for a family, read once a day by the hourly understanding Lambda.
type Built struct {
	Family string      `json:"family"`
	ReadAt time.Time   `json:"readAt"`
	Items  []BuiltItem `json:"items"`
	Stage  []BuiltItem `json:"stage,omitempty"`
	Counts []Count     `json:"counts,omitempty"`
	// Format is the words version the snapshot was written in; an older one is written again the same day.
	Format int `json:"format,omitempty"`
}

// BuiltItem is one table, prefix or index CEAP keeps, with its purpose in words and its size.
type BuiltItem struct {
	Purpose  string  `json:"purpose"`
	Store    string  `json:"store"`
	Bytes    int64   `json:"bytes"`
	Retained int64   `json:"retained,omitempty"`
	SizeAt   string  `json:"sizeAt,omitempty"`
	Engineer string  `json:"engineer"`
	USDMonth float64 `json:"usdMonth"`
}

// Count is a number of state records of one kind, from the reader that owns them; History counts are kept apart.
type Count struct {
	Kind    string `json:"kind"`
	Words   string `json:"words"`
	N       int64  `json:"n"`
	History bool   `json:"history,omitempty"`
}

// Runs is what runs on its own for a family, read every hour from the flows.
type Runs struct {
	Family string    `json:"family"`
	ReadAt time.Time `json:"readAt"`
	Items  []RunItem `json:"items"`
}

// RunItem is one flow with a schedule, an event or a new version as its trigger.
type RunItem struct {
	Flow      string    `json:"flow"`
	Title     string    `json:"title"`
	Trigger   string    `json:"trigger"`
	Services  []string  `json:"services"`
	Last      time.Time `json:"last"`
	LastState string    `json:"lastState"`
	Next      time.Time `json:"next"`
	PerRunUSD float64   `json:"perRunUsd"`
	PerDay    float64   `json:"perDay"`
}

// Cost is the family's cost: a quiet day and the 14-day average, by service, with how close each part is.
type Cost struct {
	QuietDayUSD float64            `json:"quietDayUsd"`
	Avg14USD    float64            `json:"avg14Usd"`
	Days        int                `json:"days"`
	ByService   map[string]float64 `json:"byService"`
	Accuracy    map[string]string  `json:"accuracy"`
	NotCounted  []string           `json:"notCounted"`
	Source      string             `json:"source"`
}

// BuiltReader reads the built snapshot of a family; false when none is written yet.
type BuiltReader interface {
	ReadBuilt(ctx context.Context, family string) (Built, bool, error)
}

// RunsReader reads the runs snapshot of a family; false when none is written yet.
type RunsReader interface {
	ReadRuns(ctx context.Context, family string) (Runs, bool, error)
}

// CostReader reads the cost of a family from the ledger, or from the Glue job runs before 14 ledger days.
type CostReader interface {
	ReadCost(ctx context.Context, family string, now time.Time) (Cost, error)
}

// SnapshotWriter writes one snapshot of a family; the hourly understanding Lambda calls it, and a writer that has
// nothing new to read returns nil.
type SnapshotWriter interface {
	Write(ctx context.Context, family string) error
}

// Composer writes the brief of a family's current state.
type Composer interface {
	Compose(ctx context.Context, family string) error
}

// DomainSetter keeps the owner's domain choice of a family and starts a rebuild.
type DomainSetter interface {
	SetDomain(ctx context.Context, family, domain, person string) (time.Time, error)
}
