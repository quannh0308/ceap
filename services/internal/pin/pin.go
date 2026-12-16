// Package pin keeps a write-once record of where each number CEAP shows comes from.
package pin

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	KindSQL     = "sql"
	KindJob     = "job"
	KindDerived = "derived"
	MaxInline   = 32 * 1024
	Prefix      = "PIN#"
	SortKey     = "V#1"
)

var (
	ErrExists   = errors.New("pin already stored")
	ErrNotFound = errors.New("pin not found")
	ErrRefused  = errors.New("pin refused")
	ErrNotSQL   = errors.New("only a sql pin runs again")
)

// Read is one dataset version, and the table snapshot, that a number read.
type Read struct {
	Dataset  string `json:"dataset"`
	Version  int    `json:"version"`
	Snapshot string `json:"snapshot,omitempty"`
}

// Pin is the source of one number: the SQL that counted it, the job that wrote it or the formula that made it.
type Pin struct {
	ID      string            `json:"id"`
	Kind    string            `json:"kind"`
	Label   string            `json:"label,omitempty"`
	Value   *float64          `json:"value,omitempty"`
	Reads   []Read            `json:"reads,omitempty"`
	RanAt   time.Time         `json:"ranAt,omitzero"`
	SQL     string            `json:"sql,omitempty"`
	QueryID string            `json:"queryId,omitempty"`
	Result  [][]string        `json:"result,omitempty"`
	Spilled *Spill            `json:"spilled,omitempty"`
	Job     string            `json:"job,omitempty"`
	RunID   string            `json:"runId,omitempty"`
	Output  string            `json:"output,omitempty"`
	Params  map[string]string `json:"params,omitempty"`
	Formula string            `json:"formula,omitempty"`
	Inputs  []string          `json:"inputs,omitempty"`
}

// Spill says where a result too large for the state table went.
type Spill struct {
	Key  string `json:"key"`
	Size int    `json:"size"`
	Rows int    `json:"rows"`
}

// Hash is the id of a pin: it covers what makes the number, never when it was read; a job pin also covers its value, since a job can write a new value for the same run name.
func Hash(p *Pin) string {
	parts := []string{p.Kind}
	switch p.Kind {
	case KindSQL:
		parts = append(parts, p.SQL)
		parts = append(parts, readKeys(p.Reads)...)
	case KindJob:
		parts = append(parts, p.Job, p.RunID, p.Output, strconv.FormatFloat(Number(p), 'g', -1, 64))
		parts = append(parts, readKeys(p.Reads)...)
	case KindDerived:
		parts = append(parts, p.Formula)
		parts = append(parts, p.Inputs...)
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:])
}

func readKeys(reads []Read) []string {
	out := make([]string, 0, len(reads))
	for _, r := range reads {
		out = append(out, fmt.Sprintf("%s@%d#%s", r.Dataset, r.Version, r.Snapshot))
	}
	slices.Sort(out)
	return out
}

// Encode turns a pin into the stored item body, moving a large result out to the spill store.
func Encode(p *Pin) (body, spilled []byte, err error) {
	body, err = json.Marshal(p)
	if err != nil || len(body) <= MaxInline {
		return body, nil, err
	}
	spilled, err = json.Marshal(p.Result)
	if err != nil {
		return nil, nil, err
	}
	small := *p
	small.Result, small.Spilled = nil, &Spill{Key: SpillKey(p.ID), Size: len(spilled), Rows: len(p.Result)}
	body, err = json.Marshal(&small)
	return body, spilled, err
}

// SpillKey is where a large result is kept, under the pins prefix of the account's bucket.
func SpillKey(id string) string { return "pins/" + id + ".json" }

// Number is the value of a pin as a float, for the derived pins that add or divide it.
func Number(p *Pin) float64 {
	if p.Value == nil {
		return 0
	}
	return *p.Value
}

func valueOf(v float64) *float64 { return &v }
