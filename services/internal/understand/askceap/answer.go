package askceap

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
)

const (
	StateAnswered     = "answered"
	StateCannot       = "cannot_answer"
	StateClarify      = "clarify"
	StateNeedsAnalyse = "needs_analyse"
	StateRunning      = "running"

	StrengthObserved = "observed"

	NoData        = "CEAP has no data that answers this for you."
	NeedsAnalyse  = "Asking anew needs the analyse right."
	NotCause      = "This shows what goes with what, not what causes it."
	JoinedDataset = "a joined dataset"
)

// Answer is one free ask's answer as the API returns it and the store keeps it.
type Answer struct {
	State        string             `json:"state"`
	AskID        string             `json:"askId"`
	ReadAs       string             `json:"readAs,omitempty"`
	Text         string             `json:"text,omitempty"`
	Numbers      Numbers            `json:"numbers,omitempty"`
	Phrases      Phrases            `json:"phrases,omitempty"`
	Strength     string             `json:"strength,omitempty"`
	SQL          string             `json:"sql,omitempty"`
	Version      int                `json:"version,omitempty"`
	DataDate     string             `json:"dataDate,omitempty"`
	CostUSD      float64            `json:"costUsd"`
	HiddenGroups int                `json:"hiddenGroups"`
	ReusedFrom   *Reused            `json:"reusedFrom,omitempty"`
	Previous     *Previous          `json:"previous,omitempty"`
	Limits       []string           `json:"limits,omitempty"`
	Readings     []Reading          `json:"readings,omitempty"`
	Plan         *Plan              `json:"plan,omitempty"`
	Read         []string           `json:"read,omitempty"`
	Rows         []Group            `json:"rows,omitempty"`
	QuestionID   string             `json:"questionId,omitempty"`
	Offer        string             `json:"offer,omitempty"`
	AskedAt      string             `json:"askedAt,omitempty"`
	Key          string             `json:"key,omitempty"`
	Scanned      int64              `json:"scanned,omitempty"`
	Sources      []Quoted           `json:"sources,omitempty"`
	Extra        map[string]float64 `json:"-"`
}

// Reused names the first free ask whose answer this one reuses.
type Reused struct {
	AskID   string `json:"askId"`
	AskedAt string `json:"askedAt"`
}

// Previous is the same canonical plan answered on an older version, shown beside the new number.
type Previous struct {
	Version int     `json:"version"`
	Numbers Numbers `json:"numbers"`
	AskedAt string  `json:"askedAt"`
}

// Reading is one way CEAP could read an ambiguous free ask, with its read-as line and its checked plan.
type Reading struct {
	ReadAs string `json:"readAs"`
	Plan   Plan   `json:"plan"`
}

// Request is one free ask: its text, or a reading picked from an earlier clarify, or a plan sent by Run again.
type Request struct {
	Text    string `json:"text"`
	Reading *int   `json:"reading,omitempty"`
	AskID   string `json:"askId,omitempty"`
	Plan    *Plan  `json:"plan,omitempty"`
}

// ReuseKey hashes what makes two answers the same: the canonical plan, the version, the cube build time, the clean
// rules, the plan format and the joined sources.
func ReuseKey(s *Scope, c *Checked) string {
	body, _ := json.Marshal(c.Plan)
	sum := sha256.Sum256(fmt.Appendf(nil, "%s|%d|%s|%s|%d|%s", body, c.Table.Version, s.CubeAt, s.RuleHash, PlanFormat, s.Fingerprint))
	return hex.EncodeToString(sum[:16])
}

// PlanKey hashes the canonical plan alone, to find the same plan answered on an older version.
func PlanKey(c *Checked) string {
	p := c.Plan
	body, _ := json.Marshal(p)
	sum := sha256.Sum256(fmt.Appendf(nil, "%s|%s|%d", body, c.Table.Dataset, PlanFormat))
	return hex.EncodeToString(sum[:16])
}

// Store keeps the answers of free asks by family and key, the running asks by id, and the newest answer of each plan.
type Store interface {
	ReadAnswer(ctx context.Context, family, key string) (Answer, bool, error)
	SaveAnswer(ctx context.Context, family string, a *Answer) error
	ReadAsk(ctx context.Context, family, id string) (Pending, bool, error)
	SaveAsk(ctx context.Context, family string, p *Pending) error
	ReadPlanAnswer(ctx context.Context, family, planKey string) (Answer, bool, error)
	SavePlanAnswer(ctx context.Context, family, planKey string, a *Answer) error
}

// Pending is a free ask whose queries still run, or a clarify waiting for its reading.
type Pending struct {
	AskID       string    `json:"askId"`
	State       string    `json:"state"`
	Plan        *Plan     `json:"plan,omitempty"`
	Queries     QueryIDs  `json:"queries"`
	Heavy       bool      `json:"heavy,omitempty"`
	Reservation string    `json:"reservation,omitempty"`
	Unit        string    `json:"unit,omitempty"`
	Readings    []Reading `json:"readings,omitempty"`
	Text        string    `json:"-"`
	Cause       bool      `json:"cause,omitempty"`
	Notes       []string  `json:"notes,omitempty"`
	UnitLine    string    `json:"unitLine,omitempty"`
	GroupNoun   string    `json:"groupNoun,omitempty"`
	ModelUSD    float64   `json:"modelUsd,omitempty"`
	StartedAt   string    `json:"startedAt"`
	Answer      *Answer   `json:"answer,omitempty"`
}

// QueryIDs are the Athena query ids of one answer's SQL.
type QueryIDs struct {
	Main    string `json:"main"`
	Total   string `json:"total,omitempty"`
	Hidden  string `json:"hidden,omitempty"`
	Digests string `json:"digests,omitempty"`
	Kept    string `json:"kept,omitempty"`
}
