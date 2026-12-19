package askceap

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/ingest/personal"
	"github.com/quannh0308/ceap/services/internal/models/pipeline"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
)

const (
	KindColumn        = "column"
	KindKey           = "key"
	KindPersonal      = "personal_flag"
	KindStory         = "story"
	KindFinding       = "finding"
	KindNotCollected  = "not_collected"
	KindQuestion      = "question"
	KindAnswer        = "answer"
	KindProposal      = "proposal"
	KindOutsideSource = "outside_source"
	KindModel         = "model"
	KindPractice      = "practice"

	MaxEntryText = 1500
	MaxMetaBytes = 1024
	MaxMetaKeys  = 35
	topValues    = 5
)

// Kinds are the 12 entry kinds; there is no decision kind, because the audit trail keeps its own read rule.
var Kinds = []string{KindColumn, KindKey, KindPersonal, KindStory, KindFinding, KindNotCollected, KindQuestion, KindAnswer,
	KindProposal, KindOutsideSource, KindModel, KindPractice}

// Meta is an entry's filterable metadata.
type Meta struct {
	Unit      string   `json:"unit"`
	Family    string   `json:"family"`
	Dataset   string   `json:"dataset"`
	Read      []string `json:"read"`
	Version   int      `json:"version"`
	Kind      string   `json:"kind"`
	WrittenAt string   `json:"written_at"`
	Strength  string   `json:"strength,omitempty"`
}

// Entry is one short text about one thing CEAP understood.
type Entry struct {
	ID   string `json:"id"`
	Text string `json:"text"`
	Meta Meta   `json:"metadata"`
}

// Proposal is one proposal of the family and its decision state.
type Proposal struct {
	ID, Title, Goal, State string
}

// Source is what the entry builders read: only records CEAP has already stored.
type Source struct {
	Unit      string
	At        string
	Under     *pipeline.Understanding
	Questions *cube.Questions
	Proposals []Proposal
}

// BuildEntries builds the entries of one family version and drops each one that fails a leak check.
func BuildEntries(src *Source) (kept []Entry, refused []Meta) {
	b := builder{src: src, family: src.Under.Family.ID, forbidden: forbiddenValues(src.Under)}
	b.columns()
	b.story()
	b.questions()
	b.proposals()
	b.sources()
	b.models()
	return b.kept, b.refused
}

type builder struct {
	src       *Source
	family    string
	forbidden []string
	kept      []Entry
	refused   []Meta
	seq       int
}

func (b *builder) add(kind, dset string, version int, read []string, text string) {
	b.seq++
	m := Meta{Unit: b.src.Unit, Family: b.family, Dataset: dset, Read: read, Version: version, Kind: kind, WrittenAt: b.src.At}
	if m.Read == nil {
		m.Read = []string{dset}
	}
	e := Entry{ID: entryID(b.family, version, kind, b.seq, text), Text: text, Meta: m}
	if err := CheckEntry(e, b.forbidden); err != nil {
		b.refused = append(b.refused, m)
		return
	}
	b.kept = append(b.kept, e)
}

func entryID(family string, version int, kind string, seq int, text string) string {
	sum := sha256.Sum256([]byte(text))
	return fmt.Sprintf("%s#v%d#%s#%d#%s", family, version, kind, seq, hex.EncodeToString(sum[:4]))
}

// forbiddenValues are the profile values of every hidden, key or personal column: no entry may hold one.
func forbiddenValues(u *pipeline.Understanding) []string {
	var out []string
	for i := range u.Family.Members {
		t := &u.Family.Members[i].Table
		hidden := cube.HiddenColumns(*t)
		for j := range t.Columns {
			c := &t.Columns[j]
			if !slices.Contains(hidden, c.Name) && !personalColumn(t, c.Name) {
				continue
			}
			for _, v := range c.TopValues {
				if len(v.Value) >= 3 {
					out = append(out, v.Value)
				}
			}
			out = appendBound(out, c.Min, c.Max)
		}
	}
	return out
}

func appendBound(out []string, vals ...*string) []string {
	for _, v := range vals {
		if v != nil && len(*v) >= 3 {
			out = append(out, *v)
		}
	}
	return out
}

func personalColumn(t *business.Table, name string) bool {
	n := t.Notes
	return n != nil && (n.Personal[name] != "" || slices.Contains(n.PII, name)) || slices.Contains(t.Key, name) || strings.HasSuffix(name, "__h")
}

func (b *builder) columns() {
	for i := range b.src.Under.Family.Members {
		t := &b.src.Under.Family.Members[i].Table
		if b.src.Under.Hidden[t.Dataset] {
			continue
		}
		hidden := cube.HiddenColumns(*t)
		for j := range t.Columns {
			c := &t.Columns[j]
			if personalColumn(t, c.Name) || c.Masked {
				b.add(KindPersonal, t.Dataset, t.Version, nil, fmt.Sprintf("Column %s of %s is personal or a key. CEAP never reads or shows its values.", c.Name, t.Dataset))
				continue
			}
			b.add(KindColumn, t.Dataset, t.Version, nil, columnText(t, c, slices.Contains(hidden, c.Name)))
		}
		b.links(t)
	}
	for _, c := range b.src.Under.Family.Collected {
		b.add(KindNotCollected, c.Dataset, b.versionOf(c.Dataset), nil, fmt.Sprintf("Column %s of %s was not collected before %s.", c.Column, c.Dataset, c.Since))
	}
}

func (b *builder) versionOf(dset string) int {
	for i := range b.src.Under.Family.Members {
		if m := &b.src.Under.Family.Members[i]; m.Dataset == dset {
			return m.Version
		}
	}
	return 0
}

func columnText(t *business.Table, c *dataset.ColumnProfile, hidden bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Column %s of %s", c.Name, t.Dataset)
	if n := t.Notes; n != nil && n.Meaning[c.Name] != "" {
		fmt.Fprintf(&b, ": %s", n.Meaning[c.Name])
	}
	fmt.Fprintf(&b, ". Type %s", c.Type)
	if c.RowCount > 0 {
		fmt.Fprintf(&b, ", %.0f%% filled, %d distinct values", 100*float64(c.NonNullCount)/float64(c.RowCount), c.DistinctCount)
	}
	if !hidden {
		var top []string
		for _, v := range c.TopValues {
			if v.Count >= cube.MinCellRows && len(top) < topValues {
				top = append(top, fmt.Sprintf("%s (%d rows)", v.Value, v.Count))
			}
		}
		if len(top) > 0 {
			fmt.Fprintf(&b, ". Most common: %s", strings.Join(top, ", "))
		}
	}
	b.WriteString(".")
	return clip(b.String())
}

func (b *builder) links(t *business.Table) {
	for _, l := range b.src.Under.Family.Group.Links {
		if l.From == t.Dataset && !b.src.Under.Hidden[l.To] {
			b.add(KindKey, t.Dataset, t.Version, []string{l.From, l.To}, fmt.Sprintf("Table %s links to %s by column %s.", l.From, l.To, l.Column))
		}
	}
}

func (b *builder) story() {
	s, p := b.src.Under.Story, b.src.Under.Plan
	if s == nil || p == nil {
		return
	}
	for i := range s.Statements {
		st := &s.Statements[i]
		b.add(KindStory, s.Dataset, s.Version, nil, clip(fmt.Sprintf("%s Number: %s %s, out of %s. SQL: %s", st.Text, formatNumber(st.Value, st.Value == math.Trunc(st.Value)), st.Unit, st.Denominator, st.SQL)))
	}
	for i := range s.Rules {
		r := &s.Rules[i]
		if r.Count < cube.MinCellRows {
			continue
		}
		b.add(KindFinding, s.Dataset, s.Version, nil, fmt.Sprintf("Clean rule %q (%s) drops %d rows, %.2f%% of all rows.", r.Name, r.Kind, r.Count, 100*r.Share))
	}
	for _, st := range s.Starts {
		b.add(KindNotCollected, st.Dataset, s.Version, nil, clip(st.Text))
	}
	if s.CleanDrop != "" {
		b.add(KindFinding, s.Dataset, s.Version, nil, clip(s.CleanDrop))
	}
	b.add(KindStory, s.Dataset, s.Version, nil, clip(fmt.Sprintf("%s %d rows, %d clean rows.", s.ShapeLine, s.Rows, s.CleanRows)))
}

func (b *builder) questions() {
	qs := b.src.Questions
	if qs == nil {
		return
	}
	for i := range qs.Asked {
		a := &qs.Asked[i]
		q := a.Question
		b.add(KindQuestion, qs.Dataset, qs.Version, nil, clip(fmt.Sprintf("Question %s: %s Method: %s. Readiness: %s. Why: %s", q.ID, q.Text, q.Method, q.Readiness, strings.Join(q.Why[:], " "))))
		if a.Answer.Text == "" {
			continue
		}
		b.addAnswer(qs.Dataset, qs.Version, a)
	}
	for _, c := range qs.Cannot {
		b.add(KindFinding, qs.Dataset, qs.Version, nil, clip("CEAP cannot answer: "+c))
	}
}

func (b *builder) addAnswer(dset string, version int, a *cube.Asked) {
	text := clip(fmt.Sprintf("Question: %s Answer: %s Strength: %s. SQL: %s", a.Question.Text, a.Answer.Text, a.Answer.Strength, strings.Join(a.Answer.SQL, "; ")))
	b.seq++
	m := Meta{Unit: b.src.Unit, Family: b.family, Dataset: dset, Read: []string{dset}, Version: version, Kind: KindAnswer, WrittenAt: b.src.At, Strength: a.Answer.Strength}
	e := Entry{ID: entryID(b.family, version, KindAnswer, b.seq, text), Text: text, Meta: m}
	if err := CheckEntry(e, b.forbidden); err != nil {
		b.refused = append(b.refused, m)
		return
	}
	b.kept = append(b.kept, e)
}

func (b *builder) proposals() {
	dset, version := b.mainOf()
	for _, p := range b.src.Proposals {
		b.add(KindProposal, dset, version, nil, clip(fmt.Sprintf("Proposal %s: %s. Goal: %s. State: %s.", p.ID, p.Title, p.Goal, p.State)))
	}
}

func (b *builder) mainOf() (dset string, version int) {
	if p := b.src.Under.Plan; p != nil {
		return p.Dataset, p.Version
	}
	f := b.src.Under.Family
	return f.ID, b.versionOf(f.ID)
}

func (b *builder) sources() {
	dset, version := b.mainOf()
	for i := range b.src.Under.Sources {
		s := &b.src.Under.Sources[i]
		read := []string{dset}
		if s.Dataset != "" {
			read = append(read, s.Dataset)
		}
		b.add(KindOutsideSource, dset, version, read, clip(fmt.Sprintf("Outside source %s (%s): license %s, shape %s, joins on %s, state %s.", s.Source.Title, s.Source.ID, s.Source.License, s.Source.Shape, s.Source.Key, s.Status)))
	}
}

func (b *builder) models() {
	dset, version := b.mainOf()
	for i := range b.src.Under.Models {
		m := &b.src.Under.Models[i]
		text := fmt.Sprintf("Model %s: state %s, trained on %d examples.", m.Name, m.State, m.Examples)
		if m.AUC != nil {
			text += fmt.Sprintf(" AUC %.2f.", *m.AUC)
			if *m.AUC < 0.65 {
				text += " Weak: use for ranking only."
			}
		}
		b.add(KindModel, dset, version, nil, text)
	}
}

func clip(s string) string {
	if len(s) <= MaxEntryText {
		return s
	}
	return s[:MaxEntryText-3] + "..."
}

// CheckEntry refuses an entry that may leak: a personal value in its text, a value of a hidden, key or personal
// column, a text over 1,500 characters, or metadata over 1 KB or 35 keys.
func CheckEntry(e Entry, forbidden []string) error {
	if kind, found := personal.FindInText(e.Text); found {
		return fmt.Errorf("entry holds a %s", kind)
	}
	for _, v := range forbidden {
		if strings.Contains(e.Text, v) {
			return fmt.Errorf("entry holds a value of a hidden column")
		}
	}
	if len(e.Text) > MaxEntryText {
		return fmt.Errorf("entry text is %d characters", len(e.Text))
	}
	body, _ := json.Marshal(e.Meta)
	if len(body) > MaxMetaBytes {
		return fmt.Errorf("entry metadata is %d bytes", len(body))
	}
	return nil
}

// Readable says whether every dataset an entry read is in the caller's list.
func (e *Entry) Readable(allowed []string) bool {
	for _, d := range e.Meta.Read {
		if !slices.Contains(allowed, d) {
			return false
		}
	}
	return slices.Contains(allowed, e.Meta.Dataset)
}
