package home

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"
)

const (
	SettingSK = "SETTING"
	ResultSK  = "RESULT"
	MaxFlags  = 8
)

var StatusColumns = []struct{ Name, Description string }{
	{"record_key", "The record's key, the same value as in the source table"},
	{"quality_flags", "Columns of the record that are empty and should be filled"},
	{"segment", "RFM segment of the person: Champions, Loyal, New, At risk or Dormant"},
	{"next_action", "What CEAP would do next: ask for a review, fix the data, wait or nothing"},
	{"last_asked_at", "When a campaign last chose this record"},
	{"campaign", "The campaign that last chose this record"},
	{"campaign_state", "The state of that campaign action"},
	{"risk", "Bad-review risk of this order: a chance when a champion model sets it, else the rule band rate of similar reviewed orders; empty without a score"},
	{"written_at", "When CEAP wrote this row"},
}

// StatusColumn is one column the status job writes, with what it holds.
type StatusColumn struct{ Name, Description string }

var packStatusColumns = map[string][]StatusColumn{"bank": {
	{"record_key", "The transaction's key, the same value as in the source table"},
	{"quality_flags", "Columns of the transaction that are empty and should be filled"},
	{"risk", "Fraud risk of this transaction from the Fraud check app's model; empty until the app scores it"},
	{"next_action", "What CEAP would do next: fix the data, wait or nothing. The Fraud check app decides whether a payment is held or released"},
	{"last_asked_at", "When an action last chose this transaction"},
	{"campaign", "The action that last chose this transaction"},
	{"campaign_state", "The state of that action"},
	{"written_at", "When CEAP wrote this row"},
}}

// DescribeStatusColumns lists the status columns in the words of the first active pack that has its own, else in the shop words.
func DescribeStatusColumns(f Family) []StatusColumn {
	for i := range f.Group.Packs {
		if cols, ok := packStatusColumns[f.Group.Packs[i].Name]; ok {
			return cols
		}
	}
	if !f.ShopActive() {
		return slices.Clone(plainStatusColumns)
	}
	out := make([]StatusColumn, len(StatusColumns))
	for i, c := range StatusColumns {
		out[i] = StatusColumn{c.Name, c.Description}
	}
	return out
}

// plainStatusColumns are the status columns in words for data that is not a shop: no person, order or review.
var plainStatusColumns = []StatusColumn{
	{"record_key", "The record's key, the same value as in the source table"},
	{"quality_flags", "Columns of the record that are empty and should be filled"},
	{"segment", "The group CEAP sorts the record into, such as its zone or hour band"},
	{"next_action", "What CEAP would do next: fix the data, wait or nothing"},
	{"last_asked_at", "When an action last chose this record"},
	{"campaign", "The action that last chose this record"},
	{"campaign_state", "The state of that action"},
	{"risk", "The champion model's score for the record; empty without a champion"},
	{"written_at", "When CEAP wrote this row"},
}

type Setting struct {
	Enabled bool      `json:"enabled"`
	By      string    `json:"by"`
	At      time.Time `json:"at"`
}

type Count struct {
	NextAction string `json:"nextAction"`
	Rows       int64  `json:"rows"`
}

// StatusResult is what the status job wrote last.
type StatusResult struct {
	Table       string              `json:"table"`
	Rows        int64               `json:"rows"`
	Counts      []Count             `json:"counts"`
	Sample      []map[string]string `json:"sample"`
	LastWritten string              `json:"lastWritten"`
	Versions    map[string]int      `json:"versions"`
	Risk        *RiskCounts         `json:"risk,omitempty"`
}

type RiskCounts struct {
	Scored int64   `json:"scored"`
	High   int64   `json:"high"`
	TopCut float64 `json:"topCut"`
}

// RiskPlan names the pinned score table the status job joins as the risk column.
type RiskPlan struct {
	Table   string  `json:"table"`
	Version int     `json:"version"`
	TopCut  float64 `json:"topCut"`
}

func StatusKey(id string) string { return "STATUS#" + id }

func StatusTable(id string) string { return "status_" + id }

func ReadSetting(ctx context.Context, b BlobStore, id string) (Setting, error) {
	var s Setting
	_, err := readBlob(ctx, b, StatusKey(id), SettingSK, &s)
	return s, err
}

func WriteSetting(ctx context.Context, b BlobStore, id string, s Setting) error {
	body, err := json.Marshal(s)
	if err != nil {
		return fmt.Errorf("encode status setting of %s: %w", id, err)
	}
	return b.PutBlob(ctx, StatusKey(id), SettingSK, body, s.At)
}

func ReadStatusResult(ctx context.Context, b BlobStore, id string) (StatusResult, bool, error) {
	var r StatusResult
	ok, err := readBlob(ctx, b, StatusKey(id), ResultSK, &r)
	return r, ok, err
}

func readBlob(ctx context.Context, b BlobStore, pk, sk string, into any) (bool, error) {
	body, ok, err := b.GetBlob(ctx, pk, sk)
	if err != nil || !ok {
		return false, err
	}
	if err := json.Unmarshal(body, into); err != nil {
		return false, fmt.Errorf("decode %s/%s: %w", pk, sk, err)
	}
	return true, nil
}

func PlanStatus(f Family, programs []string) Plan {
	main := f.Table(f.ID)
	p := Plan{Dataset: f.ID, Table: StatusTable(f.ID), Programs: programs,
		Main: &PlanTable{Dataset: main.Dataset, Version: main.Version, Key: firstKey(main.Key), Columns: main.Key}}
	if main.Notes != nil {
		for _, k := range main.Key {
			p.Main.Masked = p.Main.Masked || slices.Contains(main.Notes.PII, k)
		}
	}
	for i := range main.Columns {
		c := &main.Columns[i]
		if c.NullCount > 0 && f.hasRole(main.Dataset, c.Name) && len(p.Flags) < MaxFlags {
			p.Flags = append(p.Flags, Flag{Name: "no_" + c.Name, Column: c.Name})
		}
	}
	s := f.Shop
	if s.Orders != f.ID {
		return p
	}
	if rollup, ok := PlanRollup(f); ok {
		p.Lines, p.Orders, p.People, p.Reviews = rollup.Lines, rollup.Orders, rollup.People, rollup.Reviews
		p.Orders.Time = s.OrderedAt
	}
	return p
}

func firstKey(key []string) string {
	if len(key) == 0 {
		return ""
	}
	return key[0]
}
