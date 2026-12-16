package pin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"sync"
	"time"
)

// Store keeps pin items; PutPin fails with ErrExists when the id is already stored.
type Store interface {
	PutPin(ctx context.Context, id string, body []byte, at time.Time) error
	GetPin(ctx context.Context, id string) (body []byte, found bool, err error)
}

// Objects keeps results too large for the state table.
type Objects interface {
	PutObject(ctx context.Context, key string, body []byte) error
	GetObject(ctx context.Context, key string) ([]byte, error)
}

// Runner runs read-only SQL and says which query ran it.
type Runner interface {
	RunQueryID(ctx context.Context, sql string) (rows [][]string, queryID string, err error)
}

// Writer stores pins. It is safe for one request at a time; snapshots it looked up are reused.
type Writer struct {
	Store    Store
	Objects  Objects
	Runner   Runner
	Personal []string
	Now      func() time.Time

	mu    sync.Mutex
	snaps map[string]string
}

// Run checks the SQL, runs it, and pins its result with the snapshot of each table it read.
func (w *Writer) Run(ctx context.Context, label, sql string, reads []Read) (Pin, error) {
	if err := Check(sql, w.Personal); err != nil {
		return Pin{}, err
	}
	reads, err := w.withSnapshots(ctx, reads)
	if err != nil {
		return Pin{}, err
	}
	rows, qid, err := w.Runner.RunQueryID(ctx, AtSnapshots(sql, reads))
	if err != nil {
		return Pin{}, err
	}
	p := Pin{Kind: KindSQL, Label: label, SQL: sql, Reads: reads, QueryID: qid, Result: rows, Value: firstNumber(rows)}
	return w.put(ctx, &p)
}

// Job pins one output value of a job run.
func (w *Writer) Job(ctx context.Context, label, job, runID, output string, reads []Read, params map[string]string, value float64) (Pin, error) {
	p := Pin{Kind: KindJob, Label: label, Job: job, RunID: runID, Output: output, Reads: reads, Params: params, Value: valueOf(value)}
	return w.put(ctx, &p)
}

// Derived pins a number Go worked out from other pins, with the formula in words.
func (w *Writer) Derived(ctx context.Context, label, formula string, inputs []string, value float64) (Pin, error) {
	p := Pin{Kind: KindDerived, Label: label, Formula: formula, Inputs: slices.Clone(inputs), Value: valueOf(value)}
	return w.put(ctx, &p)
}

// DerivedNote is Derived with params kept beside the value, such as what the number means; the params do not change the pin id.
func (w *Writer) DerivedNote(ctx context.Context, label, formula string, inputs []string, value float64, params map[string]string) (Pin, error) {
	p := Pin{Kind: KindDerived, Label: label, Formula: formula, Inputs: slices.Clone(inputs), Value: valueOf(value), Params: params}
	return w.put(ctx, &p)
}

func (w *Writer) put(ctx context.Context, p *Pin) (Pin, error) {
	p.ID, p.RanAt = Hash(p), w.Now().UTC()
	body, spilled, err := Encode(p)
	if err != nil {
		return Pin{}, fmt.Errorf("encode pin: %w", err)
	}
	if spilled != nil {
		if err := w.Objects.PutObject(ctx, SpillKey(p.ID), spilled); err != nil {
			return Pin{}, err
		}
	}
	err = w.Store.PutPin(ctx, p.ID, body, p.RanAt)
	if errors.Is(err, ErrExists) {
		return w.Read(ctx, p.ID)
	}
	return *p, err
}

// Read returns a stored pin with its full result.
func (w *Writer) Read(ctx context.Context, id string) (Pin, error) {
	body, ok, err := w.Store.GetPin(ctx, id)
	if err != nil {
		return Pin{}, err
	}
	if !ok {
		return Pin{}, fmt.Errorf("pin %s: %w", id, ErrNotFound)
	}
	var p Pin
	if err := json.Unmarshal(body, &p); err != nil {
		return Pin{}, fmt.Errorf("decode pin %s: %w", id, err)
	}
	if p.Spilled == nil {
		return p, nil
	}
	raw, err := w.Objects.GetObject(ctx, p.Spilled.Key)
	if err != nil {
		return Pin{}, err
	}
	return p, json.Unmarshal(raw, &p.Result)
}

// Rerun is the result of running a sql pin again.
type Rerun struct {
	Same         bool
	Rows, Pinned [][]string
	QueryID, SQL string
	RanAt        time.Time
}

// Rerun runs a sql pin again, read-only, on the snapshots it stored, and says whether the result is the same.
func (w *Writer) Rerun(ctx context.Context, id string) (Rerun, error) {
	p, err := w.Read(ctx, id)
	if err != nil {
		return Rerun{}, err
	}
	if p.Kind != KindSQL {
		return Rerun{}, fmt.Errorf("pin %s is %s: %w", id, p.Kind, ErrNotSQL)
	}
	if err := ReadOnly(p.SQL); err != nil {
		return Rerun{}, err
	}
	sent := AtSnapshots(p.SQL, p.Reads)
	rows, qid, err := w.Runner.RunQueryID(ctx, sent)
	if err != nil {
		return Rerun{}, err
	}
	same := slices.EqualFunc(rows, p.Result, slices.Equal[[]string])
	return Rerun{Same: same, Rows: rows, Pinned: p.Result, QueryID: qid, SQL: sent, RanAt: w.Now().UTC()}, nil
}

func (w *Writer) withSnapshots(ctx context.Context, reads []Read) ([]Read, error) {
	out := slices.Clone(reads)
	for i := range out {
		if out[i].Snapshot != "" {
			continue
		}
		s, err := w.snapshotOf(ctx, out[i].Dataset)
		if err != nil {
			return nil, err
		}
		out[i].Snapshot = s
	}
	return out, nil
}

func (w *Writer) snapshotOf(ctx context.Context, dataset string) (string, error) {
	w.mu.Lock()
	s, ok := w.snaps[dataset]
	w.mu.Unlock()
	if ok {
		return s, nil
	}
	rows, _, err := w.Runner.RunQueryID(ctx, fmt.Sprintf(`SELECT CAST(snapshot_id AS varchar) FROM "ds_%s$snapshots" ORDER BY committed_at DESC LIMIT 1`, dataset))
	if err != nil {
		return "", fmt.Errorf("snapshot of %s: %w", dataset, err)
	}
	if len(rows) > 0 && len(rows[0]) > 0 {
		s = rows[0][0]
	}
	w.mu.Lock()
	if w.snaps == nil {
		w.snaps = map[string]string{}
	}
	w.snaps[dataset] = s
	w.mu.Unlock()
	return s, nil
}

func firstNumber(rows [][]string) *float64 {
	if len(rows) != 1 || len(rows[0]) == 0 {
		return nil
	}
	v, err := strconv.ParseFloat(rows[0][0], 64)
	if err != nil {
		return nil
	}
	return &v
}
