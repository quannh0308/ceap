package writeup

import "context"

const (
	StrengthObserved   = "observed"
	StrengthModel      = "model_checked"
	StrengthChange     = "estimated_from_change"
	StrengthProven     = "proven_by_test"
	StrengthIndustry   = "industry_source"
	DomainPicked       = "picked"
	DomainOwner        = "owner"
	DomainOther        = "other"
	DomainUnrecognised = "not_recognised"
	DataInForce        = "in_force"
	DataAgrees         = "agrees"
	DataAgainst        = "against"
	DataNotChecked     = "not_checked"
	SetterYou          = "you"
	SetterNotYou       = "not_you"
)

// Inputs are the stored records of one family state that the composer may cite; it runs no SQL of its own.
type Inputs struct {
	Family     string    `json:"family"`
	Name       string    `json:"name"`
	Shape      string    `json:"shape"`
	Role       string    `json:"role"`
	Goals      []string  `json:"goals,omitempty"`
	Tables     []Table   `json:"tables"`
	StoryTable string    `json:"storyTable,omitempty"`
	Outside    []Outside `json:"outside,omitempty"`
	Domain     Domain    `json:"domain"`
	// Pack is the pack other than general that reads the family, such as bank, and PackConfirmed whether a person
	// confirmed it.
	Pack          string      `json:"pack,omitempty"`
	PackConfirmed bool        `json:"packConfirmed,omitempty"`
	Story         []Statement `json:"story,omitempty"`
	Asked         []Answer    `json:"asked,omitempty"`
	Cannot        []string    `json:"cannot,omitempty"`
	Findings      []Finding   `json:"findings,omitempty"`
	Skipped       []Skip      `json:"skipped,omitempty"`
	Models        []Model     `json:"models,omitempty"`
	Practices     []Practice  `json:"practices,omitempty"`
	Actions       []Action    `json:"actions,omitempty"`
	FeePolicy     bool        `json:"feePolicy,omitempty"`
	Columns       []string    `json:"columns,omitempty"`
	// Waiting is why a part the brief reads is not ready yet, such as questions still being asked; the hourly sweep
	// writes such a brief again.
	Waiting string `json:"waiting,omitempty"`
	// Terms are the domain playbook's plain names for raw column words, such as Extra for the surcharge.
	Terms map[string]string `json:"terms,omitempty"`
	// Measured are the live forecast recipes' measured errors from their judge output, one fact each.
	Measured []Measured `json:"measured,omitempty"`
	// Injected says the family's outcome labels were partly added to the data, so its findings describe test data.
	Injected string `json:"injected,omitempty"`
	// InjectedWord is the injected label's word, such as fraud: each learnt line that names it says so in its fold.
	InjectedWord string `json:"injectedWord,omitempty"`
	// Lookup says the family is one table read as a lookup, so its brief reads as one.
	Lookup bool `json:"lookup,omitempty"`
}

// Table is one table of the family with its 44b noun, its rows and the profile of its columns.
type Table struct {
	Name    string   `json:"name"`
	Noun    string   `json:"noun"`
	Rows    int64    `json:"rows"`
	Version int      `json:"version"`
	From    string   `json:"from,omitempty"`
	To      string   `json:"to,omitempty"`
	Key     string   `json:"key,omitempty"`
	Columns []Column `json:"columns,omitempty"`
}

// Column is one profiled column: its name and its distinct count.
type Column struct {
	Name     string `json:"name"`
	Distinct int64  `json:"distinct"`
}

// Outside is an outside table the owner accepted, by its noun.
type Outside struct {
	Noun string `json:"noun"`
	Rows int64  `json:"rows,omitempty"`
}

// Domain is what the family's data is in the world, as the domain step or the owner set it.
type Domain struct {
	ID     string   `json:"id"`
	State  string   `json:"state"`
	Title  string   `json:"title,omitempty"`
	Place  string   `json:"place,omitempty"`
	From   []string `json:"from,omitempty"`
	Reason string   `json:"reason,omitempty"`
}

// Statement is one 46a story statement.
type Statement struct {
	ID    string  `json:"id"`
	Text  string  `json:"text"`
	Unit  string  `json:"unit,omitempty"`
	Value float64 `json:"value"`
	Link  string  `json:"link,omitempty"`
	// SQL is the statement's source query on the data lake, which the self-check runs again.
	SQL string `json:"sql,omitempty"`
}

// Answer is one 46b answered question.
type Answer struct {
	ID        string             `json:"id"`
	Text      string             `json:"text"`
	Metric    string             `json:"metric,omitempty"`
	Strength  string             `json:"strength"`
	Readiness string             `json:"readiness,omitempty"`
	Rank      int                `json:"rank"`
	Numbers   map[string]float64 `json:"numbers,omitempty"`
	Formula   string             `json:"formula,omitempty"`
	Link      string             `json:"link,omitempty"`
}

// Finding is one 48 model finding with its judge result.
type Finding struct {
	Finder string `json:"finder"`
	Text   string `json:"text"`
	Link   string `json:"link,omitempty"`
	Passed bool   `json:"passed"`
}

// Skip is a 48 finder that did not run, with its reason.
type Skip struct {
	Finder string `json:"finder"`
	Reason string `json:"reason"`
}

// Model is a 44c champion model with its held-out AUC.
type Model struct {
	Name string  `json:"name"`
	Noun string  `json:"noun"`
	AUC  float64 `json:"auc"`
	Link string  `json:"link,omitempty"`
}

// Practice is one playbook practice with its state on this family and its checks.
type Practice struct {
	ID         string          `json:"id"`
	Title      string          `json:"title"`
	Lever      string          `json:"lever,omitempty"`
	Source     *Source         `json:"source,omitempty"`
	Data       string          `json:"data"`
	Setter     string          `json:"setter"`
	SetterName string          `json:"setterName,omitempty"`
	Checks     []PracticeCheck `json:"checks,omitempty"`
}

// PracticeCheck is one check of a practice; Text is its stored result text, or Answer names the 46b answer it reads.
type PracticeCheck struct {
	ID      string             `json:"id"`
	Answer  string             `json:"answer,omitempty"`
	Text    string             `json:"text,omitempty"`
	Result  string             `json:"result"`
	Numbers map[string]float64 `json:"numbers,omitempty"`
}

// Source is a public source of a practice with the line CEAP quotes.
type Source struct {
	URL   string `json:"url"`
	Title string `json:"title,omitempty"`
	Quote string `json:"quote,omitempty"`
	Read  string `json:"read"`
}

// Action is one 46d, 48g or 49e business action the brief may suggest.
type Action struct {
	ID       string   `json:"id"`
	Kind     string   `json:"kind"`
	Mode     string   `json:"mode,omitempty"`
	Lever    string   `json:"lever,omitempty"`
	Title    string   `json:"title"`
	Who      string   `json:"who"`
	Effect   string   `json:"effect,omitempty"`
	Strength string   `json:"strength,omitempty"`
	Reach    float64  `json:"reach,omitempty"`
	Rank     int      `json:"rank"`
	Riders   bool     `json:"riders,omitempty"`
	Warning  *Warning `json:"warning,omitempty"`
}

// Warning is the group a merchant warning rests on: its sellers, rows, fraud rows and its rate against the overall.
type Warning struct {
	Type    string  `json:"type"`
	Rows    int64   `json:"rows"`
	Fraud   int64   `json:"fraud"`
	Share   float64 `json:"share"`
	Overall float64 `json:"overall"`
	Times   float64 `json:"times"`
}

// InputReader reads the stored records of a family's current state.
type InputReader interface {
	ReadInputs(ctx context.Context, family string) (Inputs, error)
}
