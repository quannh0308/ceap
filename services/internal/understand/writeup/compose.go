package writeup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/plain"
	"github.com/quannh0308/ceap/services/internal/platform/llm"
	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/platform/prices"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

const charsPerToken = 4

// Writer composes, stores and reads CEAP's brief of a family.
type Writer struct {
	Inputs   InputReader
	Versions VersionReader
	Built    BuiltReader
	Runs     RunsReader
	Cost     CostReader
	Blobs    Blobs
	Conv     llm.Converser
	Model    string
	Words    LiveWords
	// Lines runs the self-check's source queries; nil checks the rules only.
	Lines QueryRunner
	Now   func() time.Time
}

// composition is one rebuild: the picked facts by placeholder id and what each section became.
type composition struct {
	in    *Inputs
	main  Table
	facts map[string]*Fact
	order map[string][]string
	rec   *Stored
	done  map[string]bool
	ctx   context.Context
	lines QueryRunner
	// unfit counts the actions that passed their checks but did not fit the Suggests budget.
	unfit int
}

// Compose writes the brief of a family's current state; a Bedrock failure leaves the template brief.
func (w *Writer) Compose(ctx context.Context, family string) error {
	ctx = store.WithFamily(ctx, family)
	in, err := w.Inputs.ReadInputs(ctx, family)
	if err != nil {
		return fmt.Errorf("read the facts of %s: %w", family, err)
	}
	rec := w.compose(ctx, &in)
	return saveStored(ctx, w.Blobs, rec)
}

func (w *Writer) compose(ctx context.Context, in *Inputs) *Stored {
	c := newComposition(in, w.now())
	c.ctx, c.lines = ctx, w.Lines
	c.rec.SelfCheck = SelfCheckVersion
	c.pickFacts()
	l := linker{conv: w.Conv, model: w.Model}
	req := c.request()
	if !w.affordable(req) {
		l.conv = nil
	}
	got, err := l.ask(ctx, req, &c.rec.Usage)
	if failed := c.apply(got, err); len(failed) > 0 && (err == nil || errors.Is(err, errUnreadable)) {
		req.Repair = &repair{Reply: got, Failed: c.repairNotes(failed)}
		got, err = l.ask(ctx, req, &c.rec.Usage)
		c.apply(got, err)
	}
	c.useTemplates()
	c.rec.USD = usageUSD(c.rec.Usage)
	return c.rec
}

func (w *Writer) now() time.Time {
	if w.Now == nil {
		return time.Now().UTC()
	}
	return w.Now().UTC()
}

// affordable is whether one rebuild's two calls stay inside the writeup model cap, by the request's length.
func (w *Writer) affordable(req request) bool {
	body, _ := json.Marshal(req)
	price, err := prices.Price(w.Model)
	if err != nil {
		return false
	}
	return 2*price.USD(len(body)/charsPerToken, wordsTokens) <= org.WriteupModelUSD
}

func usageUSD(u Usage) float64 {
	p, err := prices.Price(u.Model)
	if err != nil {
		return 0
	}
	return p.USD(u.In, u.Out)
}

func newComposition(in *Inputs, now time.Time) *composition {
	main := MainTable(in.Tables, in.StoryTable)
	versions := map[string]int{}
	for _, t := range in.Tables {
		versions[t.Name] = t.Version
	}
	rec := &Stored{Family: in.Family, Name: in.Name, Main: MainRef{Table: main.Name, Version: main.Version}, Versions: versions,
		State: StateKey(main.Version, versions), WrittenAt: now, Checks: map[string][]Rendered{}, Waiting: in.Waiting}
	return &composition{in: in, main: main, facts: map[string]*Fact{}, order: map[string][]string{}, rec: rec, done: map[string]bool{}}
}

// pickFacts checks every candidate's own text, drops the failures, and picks the Learnt and Suggests facts whose code
// text fits the section budget, so Bedrock and the template cite the same facts.
func (c *composition) pickFacts() {
	usePlainTerms(c.in)
	fits := func(sec string) func([]Fact) bool {
		return func(fs []Fact) bool { return c.sectionWords(sec, fs, textsOf(fs)) <= Budgets[sec] }
	}
	drop := func(key, why string) { c.rec.Dropped = append(c.rec.Dropped, Dropped{Key: key, Reason: why}) }
	learnt := pickLearnt(nil, c.keep(ownerShort(learntFacts(c.in)), "c"), fits(SectionLearnt), drop)
	learnt = pickLearnt(learnt, c.keep(skipFacts(c.in.Skipped), "k"), fits(SectionLearnt), drop)
	markInjected(c.in, learnt)
	c.add(SectionLearnt, "f", learnt)
	var suggests []Fact
	candidates := c.keep(suggestFacts(c.in), "t")
	for i := range candidates {
		switch {
		case len(suggests) == maxItems:
		case fits(SectionSuggests)(append(slices.Clone(suggests), candidates[i])):
			suggests = append(suggests, candidates[i])
		default:
			c.unfit++
		}
	}
	c.add(SectionSuggests, "s", suggests)
	a := analysedTemplate(c.in, c.main)
	c.facts[a.ID], c.order[SectionAnalysed] = &a, []string{a.ID}
}

// ownerShort cuts each learnt line that gives more quantities than an owner reads at a glance, and keeps the whole
// line in its fold.
func ownerShort(facts []Fact) []Fact {
	for i := range facts {
		if short, cut := plain.OwnerShort(facts[i].Text); cut {
			facts[i].ReadAs = strings.TrimSpace(facts[i].ReadAs + " " + facts[i].Text)
			facts[i].Text = short
		}
	}
	return facts
}

// markInjected says on each learnt line drawn from a partly injected label, in its fold, that it describes test data.
func markInjected(in *Inputs, learnt []Fact) {
	if in.InjectedWord == "" {
		return
	}
	for i := range learnt {
		if strings.Contains(strings.ToLower(learnt[i].Text), strings.ToLower(in.InjectedWord)) {
			learnt[i].ReadAs = strings.TrimSpace(learnt[i].ReadAs + " " + in.Injected + " This finding describes that data.")
		}
	}
}

func textsOf(fs []Fact) []string {
	out := make([]string, len(fs))
	for i := range fs {
		out[i] = fs[i].Text
	}
	return out
}

// keep slots each fact and keeps those whose own code text passes the checks; the rest are stored as dropped.
func (c *composition) keep(facts []Fact, prefix string) []Fact {
	var out []Fact
	for i := range facts {
		f := slotFact(facts[i], fmt.Sprintf("%s%d", prefix, i+1))
		r := render(f.Template, map[string]*Fact{f.ID: &f}, c.in.FeePolicy)
		if len(r.Failed) > 0 {
			c.rec.Dropped = append(c.rec.Dropped, Dropped{Key: f.Key, Reason: strings.Join(r.Failed, ", ")})
			continue
		}
		if why := c.learntCheck(prefix, &f); why != "" {
			c.rec.Dropped = append(c.rec.Dropped, Dropped{Key: f.Key, Reason: why})
			continue
		}
		out = append(out, f)
	}
	return out
}

// learntCheck runs the self-check on the Learnt candidates, the facts and the finder skips.
func (c *composition) learntCheck(prefix string, f *Fact) string {
	if prefix == "t" {
		if why := c.tooFewCycles(f.Text); why != "" {
			return selfCheckPrefix + why
		}
	}
	if prefix != "c" && prefix != "k" {
		return ""
	}
	return c.selfCheck(f)
}

func (c *composition) add(section, prefix string, facts []Fact) {
	for i := range facts {
		f := slotFact(facts[i], fmt.Sprintf("%s%d", prefix, i+1))
		c.facts[f.ID] = &f
		c.order[section] = append(c.order[section], f.ID)
		c.rec.Facts = append(c.rec.Facts, f)
	}
}

// slotFact gives a fact its placeholder id and cuts its text into slots; a suggestion's who-acts is one more slot,
// unless its text already names who.
func slotFact(f Fact, id string) Fact {
	f.ID = id
	if f.Base == "" {
		f.Base = f.Text
	}
	s := cutSlots(id, f.Base)
	f.Template, f.Slots = s.Template, s.Slots
	if f.Action != nil && f.Action.Who != "" && !strings.Contains(strings.ToLower(f.Base), strings.ToLower(f.Action.Who)) {
		who := Slot{Name: id + ".who", Phrase: capitalise(f.Action.Who) + "."}
		f.Slots = append(f.Slots, who)
		f.Template += " {" + who.Name + "}"
	}
	f.Text = fillCode(f.Template, f.Slots)
	return f
}

func capitalise(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

var checkHelp = map[string]string{CheckPlaceholder: "use every placeholder of each fact once, and only known ones",
	CheckDigit: "write no digit outside a placeholder", CheckDirection: "write no direction or comparison word outside a placeholder",
	CheckClaims: "a comparison or superlative contradicts the numbers", CheckKeep: "keep every keep phrase word for word",
	CheckID: "name no table or column id", CheckCause: "write no cause word", CheckFee: "name no fee, price or surcharge",
	CheckOneFact: "one fact per item", CheckPlaybook: "say nothing about what other businesses do",
	CheckGroup: "say nothing about the members of a small group", CheckBudget: "the section is too long: use fewer words",
	CheckPersonal: "write no personal value", CheckReply: "answer with the JSON asked for", CheckNewWord: "add no word of your own",
	CheckStutter: "put no word next to a placeholder that its own words already hold there"}

// repairNotes says in words what each failed section did wrong, with the words Bedrock added on its own.
func (c *composition) repairNotes(failed map[string][]string) map[string][]string {
	out := map[string][]string{}
	for sec, checks := range failed {
		for _, check := range checks {
			out[sec] = append(out[sec], checkHelp[check])
		}
		for _, r := range c.rec.Checks[sec] {
			if len(r.NewWords) > 0 {
				out[sec] = append(out[sec], "these words are not in the item's text and not link words: "+strings.Join(r.NewWords, ", "))
			}
		}
	}
	return out
}
