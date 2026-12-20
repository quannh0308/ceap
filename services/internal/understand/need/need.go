package need

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

const (
	SourceTemplate = "template"
	SourceMeasured = "measured"
	SourceProposed = "proposed"

	StatusOpen      = "open"
	StatusProposed  = "proposed"
	StatusRejected  = "rejected"
	StatusDelivered = "delivered"

	RequestOpen      = "open"
	RequestAccepted  = "accepted"
	RequestDelivered = "delivered"
	RequestDeclined  = "declined"

	ChannelCopy = "copy"

	EmptyFloor  = 0.05
	MaxProposed = 5
)

var (
	ErrNeedNotFound  = errors.New("data need not found")
	ErrBadNeedReview = errors.New("only a proposed need can be accepted or rejected")
	ErrBadRequest    = errors.New("bad data request")
)

// Requirement is one column a template or an action kind needs, from an app manifest.
type Requirement struct {
	ID       string   `yaml:"id" json:"id"`
	What     string   `yaml:"what" json:"what"`
	Why      string   `yaml:"why" json:"why"`
	AnyOf    []string `yaml:"anyOf" json:"anyOf"`
	Column   string   `yaml:"column" json:"column"`
	Type     string   `yaml:"type" json:"type"`
	Personal bool     `yaml:"personal,omitempty" json:"personal,omitempty"`
}

type Suggestion struct {
	Column   string
	Type     string
	Personal bool
}

type Effect struct {
	Measured bool
	Rows     int64
	Text     string
}

type Request struct {
	NeedID    string
	Channel   string
	Status    string
	SentAt    time.Time
	UpdatedBy string
	What      string
	Rows      int64
	Unlocks   []string
}

type Need struct {
	ID        string
	Source    string
	What      string
	Why       string
	Unlocks   []string
	Rows      int64
	Effect    Effect
	Suggested *Suggestion
	Status    string
	Request   *Request
}

type Column struct {
	Name  string
	Empty int64
	Kind  string
}

type Unlocker struct {
	Name     string
	Requires []Requirement
}

type Input struct {
	Rows     int64
	Columns  []Column
	Unlocks  []Unlocker
	Stored   []Need
	Requests []Request
}

func FindNeeds(in Input) []Need {
	var out []Need
	for _, u := range in.Unlocks {
		if !fits(u, in.Columns) {
			continue
		}
		for _, r := range u.Requires {
			out = addRequirement(out, in, u.Name, r)
		}
	}
	for i := range in.Stored {
		n := in.Stored[i]
		if n.Status != StatusRejected && !hasColumn(in.Columns, n.Suggested) {
			n.Rows = in.Rows
			out = append(out, n)
		}
	}
	out = attachRequests(out, in.Requests)
	RankNeeds(out)
	return out
}

// fits says whether an app fits the data: the data holds at least one column it requires. An app that fits nothing,
// such as a shop catalog app on taxi rides, asks for no column. CEAP's own actions always may ask.
func fits(u Unlocker, cols []Column) bool {
	if slices.ContainsFunc(ActionKinds, func(a Unlocker) bool { return a.Name == u.Name }) {
		return true
	}
	return slices.ContainsFunc(u.Requires, func(r Requirement) bool { _, ok := matchColumn(r, cols); return ok })
}

func addRequirement(out []Need, in Input, unlock string, r Requirement) []Need {
	col, found := matchColumn(r, in.Columns)
	n := buildTemplateNeed(r, in.Rows)
	if found {
		if float64(col.Empty) <= EmptyFloor*float64(in.Rows) {
			return out
		}
		n = buildCoverageNeed(r, col, in.Rows)
	}
	if i := slices.IndexFunc(out, func(o Need) bool { return o.ID == n.ID }); i >= 0 {
		if !slices.Contains(out[i].Unlocks, unlock) {
			out[i].Unlocks = append(out[i].Unlocks, unlock)
		}
		return out
	}
	n.Unlocks = []string{unlock}
	return append(out, n)
}

func matchColumn(r Requirement, cols []Column) (Column, bool) {
	for _, c := range cols {
		name := normalize(c.Name)
		if slices.ContainsFunc(r.AnyOf, func(part string) bool { return strings.Contains(name, normalize(part)) || c.Kind == part }) {
			return c, true
		}
	}
	return Column{}, false
}

func hasColumn(cols []Column, s *Suggestion) bool {
	if s == nil {
		return false
	}
	return slices.ContainsFunc(cols, func(c Column) bool { return normalize(c.Name) == normalize(s.Column) })
}

func normalize(name string) string {
	return strings.NewReplacer("_", "", " ", "", "-", "").Replace(strings.ToLower(name))
}

func buildTemplateNeed(r Requirement, rows int64) Need {
	return Need{ID: SourceTemplate + ":" + r.ID, Source: SourceTemplate, What: "No " + r.What, Why: r.Why, Rows: rows,
		Effect:    Effect{Text: "Not measured: no row has it, so nothing it unlocks can start."},
		Suggested: &Suggestion{Column: r.Column, Type: r.Type, Personal: r.Personal}, Status: StatusOpen}
}

func buildCoverageNeed(r Requirement, c Column, rows int64) Need {
	share := 100 * float64(c.Empty) / float64(rows)
	return Need{ID: SourceMeasured + ":" + c.Name, Source: SourceMeasured,
		What: fmt.Sprintf("%s is empty on %s rows (%.1f%%)", c.Name, FormatCount(c.Empty), share), Why: r.Why, Rows: c.Empty,
		Effect: Effect{Measured: true, Rows: c.Empty,
			Text: fmt.Sprintf("%s rows that no program can act on until %s is filled.", FormatCount(c.Empty), c.Name)},
		Suggested: &Suggestion{Column: c.Name, Type: r.Type, Personal: r.Personal}, Status: StatusOpen}
}

func attachRequests(needs []Need, requests []Request) []Need {
	for k := range requests {
		r := requests[k]
		i := slices.IndexFunc(needs, func(n Need) bool { return n.ID == r.NeedID })
		if i >= 0 {
			needs[i].Request = &r
			continue
		}
		r.Status = RequestDelivered
		needs = append(needs, buildDeliveredNeed(r))
	}
	return needs
}

func buildDeliveredNeed(r Request) Need {
	what := cmp.Or(r.What, r.NeedID)
	n := Need{ID: r.NeedID, Source: sourceOf(r.NeedID), What: what, Why: "A new dataset version has this data.",
		Unlocks: r.Unlocks, Rows: r.Rows, Status: StatusDelivered, Request: &r}
	n.Effect = Effect{Measured: r.Rows > 0, Rows: r.Rows, Text: describeGain(r)}
	return n
}

func describeGain(r Request) string {
	var parts []string
	if r.Rows > 0 {
		parts = append(parts, FormatCount(r.Rows)+" rows are now actionable.")
	}
	if len(r.Unlocks) > 0 {
		parts = append(parts, "Now available: "+strings.Join(r.Unlocks, ", ")+".")
	}
	return strings.Join(parts, " ")
}

func sourceOf(id string) string {
	source, _, _ := strings.Cut(id, ":")
	return source
}

func RankNeeds(needs []Need) {
	slices.SortStableFunc(needs, func(a, b Need) int {
		return cmp.Or(cmp.Compare(rankOf(a), rankOf(b)), cmp.Compare(b.Rows, a.Rows), cmp.Compare(len(b.Unlocks), len(a.Unlocks)))
	})
}

func rankOf(n Need) int {
	switch {
	case n.Status == StatusDelivered:
		return 4
	case n.Effect.Measured:
		return 0
	case n.Source == SourceTemplate:
		return 1
	case n.Status == StatusOpen:
		return 2
	}
	return 3
}

func ReviewNeed(n Need, action string) (Need, error) {
	if n.Source != SourceProposed || n.Status != StatusProposed && n.Status != StatusOpen {
		return Need{}, fmt.Errorf("review need %s: %w", n.ID, ErrBadNeedReview)
	}
	switch action {
	case "accept":
		n.Status = StatusOpen
	case "reject":
		n.Status = StatusRejected
	default:
		return Need{}, fmt.Errorf("review need %s with %q: %w", n.ID, action, ErrBadNeedReview)
	}
	return n, nil
}

func FormatCount(n int64) string {
	s := fmt.Sprint(n)
	var b strings.Builder
	for i, r := range s {
		if i > 0 && n >= 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// DescribeReach says which personal contact column a campaign reaches people through, or false when there is none.
func DescribeReach(cols []Column, rows int64, confirmed bool) (string, bool) {
	i := slices.IndexFunc(cols, func(c Column) bool { return c.Kind == "phone" || c.Kind == "email" })
	if i < 0 {
		return "", false
	}
	what := map[string]string{"phone": "Phone numbers", "email": "Email addresses"}[cols[i].Kind]
	if !confirmed {
		return what + " are kept in the personal store; campaigns can reach people once you confirm what each column means.", true
	}
	return fmt.Sprintf("%s are kept in the personal store; campaigns can reach %s people.", what, FormatCount(rows-cols[i].Empty)), true
}
