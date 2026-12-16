// Package audit keeps the append-only trail of decisions: who decided what, when, with which pinned numbers.
package audit

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

const (
	Prefix      = "AUDIT#"
	IndexPrefix = "AUDITIDX#"
	SortPrefix  = "T#"
	RootUnit    = "u_root"
	TimeLayout  = "2006-01-02T15:04:05.000000000Z"
	MaxPage     = 100
	DefaultPage = 50

	ActorPerson = "person"
	ActorCEAP   = "ceap"
	ActorAgent  = "agent"
)

var ErrExists = errors.New("audit entry already stored")

// Object is the thing a decision was about, with the page that shows it.
type Object struct {
	Kind    string `json:"kind"`
	ID      string `json:"id"`
	Label   string `json:"label"`
	To      string `json:"to,omitempty"`
	Program string `json:"program,omitempty"`
}

// Entry is one decision. It is written once and never changed.
type Entry struct {
	ID        string    `json:"id"`
	At        time.Time `json:"at"`
	Unit      string    `json:"unit"`
	Actor     string    `json:"actor"`
	ActorKind string    `json:"actorKind"`
	Verb      string    `json:"verb"`
	Text      string    `json:"text"`
	Object    Object    `json:"object"`
	Pins      []string  `json:"pins"`
	Before    string    `json:"before,omitempty"`
	After     string    `json:"after,omitempty"`
	Note      string    `json:"note,omitempty"`
	Legacy    bool      `json:"legacy,omitempty"`
}

// Store keeps entries; PutEntry fails with ErrExists when the key is already stored, and the store has no update or delete.
// PutEntry also writes the entry's index item under its unit, in the same transaction.
type Store interface {
	PutEntry(ctx context.Context, pk, sk string, body []byte, unit string, at time.Time) error
	ListEntries(ctx context.Context, pk, before string, limit int) (bodies [][]byte, last string, err error)
	ListUnitEntries(ctx context.Context, units []string, before string, limit int) (bodies [][]byte, last string, err error)
}

// Trail writes and reads the entries of one account.
type Trail struct {
	Store   Store
	Account string
	Now     func() time.Time
	Random  io.Reader
}

func Key(account string) string { return Prefix + account }

// IndexKey is the partition of a unit's index items; it names the unit id, so a unit move keeps old items right.
func IndexKey(unit string) string { return IndexPrefix + unit }

func SortKey(at time.Time, id string) string {
	return SortPrefix + at.UTC().Format(TimeLayout) + "#" + id
}

// NewID makes a sortable id: the time in milliseconds, then 8 random bytes.
func NewID(at time.Time, r io.Reader) (string, error) {
	b := make([]byte, 8)
	if _, err := io.ReadFull(r, b); err != nil {
		return "", fmt.Errorf("make an audit id: %w", err)
	}
	return fmt.Sprintf("%013x%s", at.UnixMilli(), hex.EncodeToString(b)), nil
}

// LegacyID is the id of an entry copied from an older history, so a second copy finds the first.
func LegacyID(at time.Time, source string) string {
	sum := sha256.Sum256([]byte(source))
	return fmt.Sprintf("%013x%s", at.UnixMilli(), hex.EncodeToString(sum[:8]))
}

// Record stores a new entry and returns it with its id, time and unit.
func (t Trail) Record(ctx context.Context, e Entry) (Entry, error) {
	if e.At.IsZero() {
		e.At = t.Now()
	}
	e.At = e.At.UTC()
	if e.ID == "" {
		id, err := NewID(e.At, t.random())
		if err != nil {
			return Entry{}, err
		}
		e.ID = id
	}
	e.Unit = cmpOr(e.Unit, RootUnit)
	if e.Pins == nil {
		e.Pins = []string{}
	}
	body, err := json.Marshal(e)
	if err != nil {
		return Entry{}, fmt.Errorf("encode audit %s: %w", e.Verb, err)
	}
	if err := t.Store.PutEntry(ctx, Key(t.Account), SortKey(e.At, e.ID), body, e.Unit, e.At); err != nil {
		return Entry{}, err
	}
	return e, nil
}

// List reads a page of entries, newest first, and the cursor for the page after it.
func (t Trail) List(ctx context.Context, before string, limit int) ([]Entry, string, error) {
	limit, err := checkPage(before, limit)
	if err != nil {
		return nil, "", err
	}
	bodies, last, err := t.Store.ListEntries(ctx, Key(t.Account), before, limit)
	if err != nil {
		return nil, "", err
	}
	return decodeEntries(bodies, last)
}

// ListUnits reads a page of the entries of some units, newest first, through their index items.
func (t Trail) ListUnits(ctx context.Context, units []string, before string, limit int) ([]Entry, string, error) {
	limit, err := checkPage(before, limit)
	if err != nil {
		return nil, "", err
	}
	bodies, last, err := t.Store.ListUnitEntries(ctx, units, before, limit)
	if err != nil {
		return nil, "", err
	}
	return decodeEntries(bodies, last)
}

func checkPage(before string, limit int) (int, error) {
	if before != "" && !strings.HasPrefix(before, SortPrefix) {
		return 0, fmt.Errorf("audit cursor %q: %w", before, ErrBadCursor)
	}
	if limit <= 0 || limit > MaxPage {
		return DefaultPage, nil
	}
	return limit, nil
}

func decodeEntries(bodies [][]byte, last string) ([]Entry, string, error) {
	out := make([]Entry, 0, len(bodies))
	for _, b := range bodies {
		var e Entry
		if err := json.Unmarshal(b, &e); err != nil {
			return nil, "", fmt.Errorf("decode audit entry: %w", err)
		}
		out = append(out, e)
	}
	return out, last, nil
}

var ErrBadCursor = errors.New("not an audit cursor")

func (t Trail) random() io.Reader {
	if t.Random != nil {
		return t.Random
	}
	return rand.Reader
}

func cmpOr(v, fallback string) string {
	if v == "" {
		return fallback
	}
	return v
}
