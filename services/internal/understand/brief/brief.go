// Package brief reads a person's brief about a dataset family into claims, checks them against the data and proposes goals.
package brief

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/understand/home"
)

const (
	MaxChars = 4000

	KindDefinition = "definition"
	KindGoal       = "goal"
	KindLimit      = "limit"

	Confirmed    = "confirmed"
	Contradicted = "contradicted"
	CannotTest   = "cannot_test"

	TemplateIdentity = "identity"
	TemplateRule     = "rule"
	TemplateOutcome  = "outcome"
	TemplateSetting  = "setting"
	TemplateNone     = "none"

	ModeDataOnly = "data_only"
	ModeBrief    = "brief"

	StateNone    = "none"
	StateReading = "reading"
	StateReady   = "ready"
	StateFailed  = "failed"

	SourceBrief = "brief"
	SourceData  = "data"
	SourceBoth  = "both"

	latestSK = "LATEST"
)

// Version is one saved brief.
type Version struct {
	Version int       `json:"version"`
	Text    string    `json:"text"`
	Author  string    `json:"author,omitempty"`
	SavedAt time.Time `json:"savedAt"`
}

// Measured is one number a check query returned.
type Measured struct {
	Name  string  `json:"name"`
	Value float64 `json:"value"`
}

// Check is the pinned query that confirmed, contradicted or could not test a claim.
type Check struct {
	Result   string     `json:"result"`
	Template string     `json:"template"`
	Detail   string     `json:"detail"`
	Numbers  []Measured `json:"numbers"`
	SQL      string     `json:"sql,omitempty"`
}

// Claim is one statement the stage model took from a brief, with the parts a check template reads.
type Claim struct {
	ID          string `json:"id"`
	Kind        string `json:"kind"`
	Text        string `json:"text"`
	Sentence    string `json:"sentence"`
	Table       string `json:"table,omitempty"`
	Template    string `json:"template,omitempty"`
	Column      string `json:"column,omitempty"`
	Against     string `json:"against,omitempty"`
	Scope       string `json:"scope,omitempty"`
	Condition   string `json:"condition,omitempty"`
	Outcome     string `json:"outcome,omitempty"`
	HorizonDays int    `json:"horizonDays,omitempty"`
	Act         string `json:"act,omitempty"`
	Setting     string `json:"setting,omitempty"`
	Value       string `json:"value,omitempty"`
	Check       Check  `json:"check"`
}

// Columns lists the columns a claim names.
func (c Claim) Columns() []string {
	var out []string
	for _, col := range []string{c.Column, c.Against} {
		if col != "" {
			out = append(out, col)
		}
	}
	return out
}

// Read is what CEAP made of one brief version: its claims and the goals they shaped.
type Read struct {
	Version int       `json:"version"`
	State   string    `json:"state"`
	Error   string    `json:"error,omitempty"`
	Claims  []Claim   `json:"claims"`
	Goals   []Goal    `json:"goals,omitempty"`
	ReadAt  time.Time `json:"readAt,omitzero"`
}

// Stored is the brief of a family: every version and what CEAP read from the latest.
type Stored struct {
	Versions []Version `json:"versions"`
	Read     Read      `json:"read"`
}

// Latest is the newest brief version, if any.
func (s Stored) Latest() (Version, bool) {
	if len(s.Versions) == 0 {
		return Version{}, false
	}
	return s.Versions[len(s.Versions)-1], true
}

// Mode says whether CEAP works from the data alone or from data and a brief.
func (s Stored) Mode() string {
	if len(s.Versions) == 0 {
		return ModeDataOnly
	}
	return ModeBrief
}

func Key(id string) string { return "BRIEF#" + id }

func ReadStored(ctx context.Context, b home.BlobStore, id string) (Stored, error) {
	body, ok, err := b.GetBlob(ctx, Key(id), latestSK)
	if err != nil || !ok {
		return Stored{}, err
	}
	var s Stored
	if err := json.Unmarshal(body, &s); err != nil {
		return Stored{}, fmt.Errorf("decode brief of %s: %w", id, err)
	}
	return s, nil
}

func WriteStored(ctx context.Context, b home.BlobStore, id string, s Stored, now time.Time) error {
	body, err := json.Marshal(s)
	if err != nil {
		return fmt.Errorf("encode brief of %s: %w", id, err)
	}
	return b.PutBlob(ctx, Key(id), latestSK, body, now)
}

// AddVersion saves a new brief version and marks it as being read.
func AddVersion(ctx context.Context, b home.BlobStore, id, text, author string, now time.Time) (Stored, error) {
	text = strings.TrimSpace(text)
	if text == "" || len([]rune(text)) > MaxChars {
		return Stored{}, fmt.Errorf("%w: a brief is 1-%d characters", ErrBadBrief, MaxChars)
	}
	s, err := ReadStored(ctx, b, id)
	if err != nil {
		return Stored{}, err
	}
	v := Version{Version: len(s.Versions) + 1, Text: text, Author: author, SavedAt: now.UTC()}
	s.Versions = append(s.Versions, v)
	s.Read = Read{Version: v.Version, State: StateReading, Claims: []Claim{}}
	return s, WriteStored(ctx, b, id, s, now)
}

// GoalRecord is the stored list of a family's goals with where each came from and the outcome it is measured by.
type GoalRecord struct {
	Mode  string      `json:"mode"`
	Goals []GoalEntry `json:"goals"`
}

// GoalEntry is one stored goal.
type GoalEntry struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Source  string `json:"source"`
	Origin  string `json:"origin,omitempty"`
	Outcome string `json:"outcome"`
	State   string `json:"state"`
}

func GoalsKey(id string) string { return "GOALS#" + id }

// WriteGoals stores the family's current goals under GOALS#<family>.
func WriteGoals(ctx context.Context, b home.BlobStore, id, mode string, goals []Goal, now time.Time) error {
	r := GoalRecord{Mode: mode, Goals: make([]GoalEntry, 0, len(goals))}
	for n := range goals {
		g := &goals[n]
		r.Goals = append(r.Goals, GoalEntry{ID: g.ID, Title: g.Title, Source: g.Source, Origin: g.Origin, Outcome: g.Outcome.Name, State: g.Outcome.State})
	}
	body, err := json.Marshal(r)
	if err != nil {
		return fmt.Errorf("encode goals of %s: %w", id, err)
	}
	return b.PutBlob(ctx, GoalsKey(id), latestSK, body, now)
}

// ReadGoals reads the stored goals of a family.
func ReadGoals(ctx context.Context, b home.BlobStore, id string) (GoalRecord, error) {
	body, ok, err := b.GetBlob(ctx, GoalsKey(id), latestSK)
	if err != nil || !ok {
		return GoalRecord{}, err
	}
	var r GoalRecord
	if err := json.Unmarshal(body, &r); err != nil {
		return GoalRecord{}, fmt.Errorf("decode goals of %s: %w", id, err)
	}
	return r, nil
}
