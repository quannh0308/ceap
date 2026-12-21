package home

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
)

const (
	StateReady       = "ready"
	StateBuilding    = "building"
	StateUnavailable = "unavailable"
	RollupSK         = "PRODUCT"
	RebuildAfter     = 45 * time.Minute
)

// PlanTable names one pinned table of a job plan and the columns the job reads from it.
type PlanTable struct {
	Dataset  string   `json:"dataset"`
	Version  int      `json:"version"`
	Key      string   `json:"key"`
	Item     string   `json:"item,omitempty"`
	Person   string   `json:"person,omitempty"`
	Amount   string   `json:"amount,omitempty"`
	Quantity string   `json:"quantity,omitempty"`
	Status   string   `json:"status,omitempty"`
	Done     string   `json:"done,omitempty"`
	Category string   `json:"category,omitempty"`
	Name     string   `json:"name,omitempty"`
	Photos   string   `json:"photos,omitempty"`
	Score    string   `json:"score,omitempty"`
	Time     string   `json:"time,omitempty"`
	Masked   bool     `json:"masked,omitempty"`
	Columns  []string `json:"columns,omitempty"`
}

// Plan is what the rollup and status jobs read: the family tables at fixed versions.
type Plan struct {
	Dataset  string      `json:"dataset"`
	Table    string      `json:"table"`
	Lines    *PlanTable  `json:"lines,omitempty"`
	Orders   *PlanTable  `json:"orders,omitempty"`
	People   *PlanTable  `json:"people,omitempty"`
	Products *PlanTable  `json:"products,omitempty"`
	Reviews  *PlanTable  `json:"reviews,omitempty"`
	Main     *PlanTable  `json:"main,omitempty"`
	Flags    []Flag      `json:"flags,omitempty"`
	Programs []string    `json:"programs,omitempty"`
	Empty    []PlanTable `json:"empty,omitempty"`
	Risk     *RiskPlan   `json:"risk,omitempty"`
}

type Flag struct {
	Name   string `json:"name"`
	Column string `json:"column"`
}

// Rollup is the stored state of the product rollup, written by the job and read by the API.
type Rollup struct {
	Status           string           `json:"status"`
	Table            string           `json:"table"`
	Versions         map[string]int   `json:"versions"`
	Rows             int64            `json:"rows"`
	Filters          map[string]int64 `json:"filters"`
	NoReviewPeople   int64            `json:"noReviewPeople"`
	NoReviewProducts int64            `json:"noReviewProducts"`
	FewPhotoPeople   int64            `json:"fewPhotoPeople"`
	Buyers           int64            `json:"buyers"`
	EmptyRecords     map[string]int64 `json:"emptyRecords"`
	BuiltAt          string           `json:"builtAt,omitempty"`
	Named            bool             `json:"named,omitempty"`
	StartedAt        time.Time        `json:"startedAt,omitzero"`
}

type BlobStore interface {
	PutBlob(ctx context.Context, pk, sk string, body []byte, at time.Time) error
	GetBlob(ctx context.Context, pk, sk string) (body []byte, found bool, err error)
}

type JobStarter interface {
	StartJob(ctx context.Context, job string, plan Plan) error
}

func RollupTable(id string) string { return "rollup_" + id + "_product" }

func RollupKey(id string) string { return "ROLLUP#" + id }

func planTable(f Family, id string) *PlanTable {
	t := f.Table(id)
	if t.Dataset == "" {
		return nil
	}
	return &PlanTable{Dataset: t.Dataset, Version: t.Version}
}

func PlanRollup(f Family) (Plan, bool) {
	s := f.Shop
	if !s.HasItems() {
		return Plan{}, false
	}
	p := Plan{Dataset: f.ID, Table: RollupTable(f.ID), Lines: planTable(f, s.Lines)}
	p.Lines.Key, p.Lines.Item, p.Lines.Amount, p.Lines.Quantity = s.OrderKey, s.Item, s.Amount, s.Quantity
	p.Lines.Person, p.Lines.Name = s.Buyer, s.Name
	if p.Orders = planTable(f, s.Orders); p.Orders != nil {
		p.Orders.Key, p.Orders.Person, p.Orders.Status, p.Orders.Done = s.OrderKey, s.Buyer, s.Status, s.Done
		p.Lines.Person = ""
	}
	if p.People = planTable(f, s.People); p.People != nil {
		p.People.Key, p.People.Person = s.PeopleKey, s.Person
	}
	if p.Reviews = planTable(f, s.Reviews); p.Reviews != nil {
		p.Reviews.Key, p.Reviews.Score = s.OrderKey, s.Score
	}
	if p.Products = planTable(f, s.Products); p.Products != nil {
		p.Products.Key, p.Products.Category, p.Products.Photos = s.Item, s.Category, s.Photos
		p.Products.Columns = otherColumns(f.Table(s.Products).Columns, s.Item)
	}
	for _, r := range PlanRequests(f) {
		t := planTable(f, r.Dataset)
		for i := range r.Columns {
			t.Columns = append(t.Columns, r.Columns[i].Column)
		}
		p.Empty = append(p.Empty, *t)
	}
	return p, p.Lines.Person != "" || p.Orders != nil
}

func (p Plan) Versions() map[string]int {
	out := map[string]int{}
	for _, t := range []*PlanTable{p.Lines, p.Orders, p.People, p.Products, p.Reviews, p.Main} {
		if t != nil {
			out[t.Dataset] = t.Version
		}
	}
	return out
}

func ReadRollup(ctx context.Context, b BlobStore, id string) (Rollup, bool, error) {
	body, ok, err := b.GetBlob(ctx, RollupKey(id), RollupSK)
	if err != nil || !ok {
		return Rollup{}, false, err
	}
	var r Rollup
	if err := json.Unmarshal(body, &r); err != nil {
		return Rollup{}, false, fmt.Errorf("decode rollup of %s: %w", id, err)
	}
	return r, true, nil
}

// RefreshRollup starts a rollup build when the stored one read other versions, unless a build started recently.
func RefreshRollup(ctx context.Context, b BlobStore, jobs JobStarter, job string, p Plan, now time.Time) (Rollup, error) {
	r, _, err := ReadRollup(ctx, b, p.Dataset)
	if err != nil {
		return Rollup{}, err
	}
	want := p.Versions()
	fresh := (r.EmptyRecords != nil || len(p.Empty) == 0) && (r.Named || p.Lines == nil || p.Lines.Name == "")
	if maps.Equal(r.Versions, want) && r.Status == StateReady && fresh {
		return r, nil
	}
	if r.Status == StateBuilding && maps.Equal(r.Versions, want) && now.Sub(r.StartedAt) < RebuildAfter {
		return r, nil
	}
	if jobs == nil {
		return r, nil
	}
	if err := jobs.StartJob(ctx, job, p); err != nil {
		return Rollup{}, err
	}
	building := r
	building.Status, building.Versions, building.StartedAt = StateBuilding, want, now
	body, err := json.Marshal(building)
	if err != nil {
		return Rollup{}, fmt.Errorf("encode rollup of %s: %w", p.Dataset, err)
	}
	if err := b.PutBlob(ctx, RollupKey(p.Dataset), RollupSK, body, now); err != nil {
		return Rollup{}, err
	}
	return building, nil
}

func otherColumns(cols []dataset.ColumnProfile, key string) []string {
	var out []string
	for i := range cols {
		if cols[i].Name != key {
			out = append(out, cols[i].Name)
		}
	}
	return out
}
