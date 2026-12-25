package writeup

import (
	"regexp"
	"slices"
	"strings"
	"time"
)

// analysedFact is the opening sentence as a fact whose slots are the family, its main count, its range, its other
// tables and the domain line, so Bedrock writes only the words between them.
func analysedFact(in *Inputs, main Table, listed int, withFrom bool) Fact {
	slots := []Slot{{Name: "a1.name", Phrase: in.Name}, {Name: "a1.main", Phrase: count(main.Rows) + " " + plural(main.Noun, main.Rows)}}
	tmpl := "CEAP analysed {a1.name}: {a1.main}"
	if r := mainRange(main, in.Tables); r != "" {
		slots = append(slots, Slot{Name: "a1.range", Phrase: r})
		tmpl += ", {a1.range}"
	}
	if others := othersPhrase(in, main, listed); others != "" {
		slots = append(slots, Slot{Name: "a1.others", Phrase: others})
		tmpl += ", with {a1.others}"
	} else {
		tmpl += ". No other tables"
	}
	domain := domainLine(in, withFrom)
	if in.Lookup {
		domain = "It is a lookup: each row names one " + main.Noun + " for other data to join, so CEAP reads no kind of business into it."
	}
	slots = append(slots, Slot{Name: "a1.domain", Phrase: domain})
	tmpl += ". {a1.domain}"
	if in.Injected != "" {
		slots = append(slots, Slot{Name: "a1.injected", Phrase: in.Injected})
		tmpl += " {a1.injected}"
	}
	if from := storyFrom(in, main); from != "" {
		slots = append(slots, Slot{Name: "a1.from", Phrase: from})
		tmpl += " {a1.from}"
	}
	f := Fact{ID: "a1", Key: "family:" + in.Family, Kind: "family", Section: SectionAnalysed, Strength: StrengthObserved, Slots: slots, Template: tmpl}
	f.Text = fillCode(tmpl, slots)
	return f
}

// storyFrom says, when the summary was built from another table than the one the brief leads with, which table its
// findings come from and that the lead table has none of its own, so no reader takes them for the larger table's.
func storyFrom(in *Inputs, main Table) string {
	i := slices.IndexFunc(in.Tables, func(t Table) bool { return t.Name == in.StoryTable })
	if in.StoryTable == "" || in.StoryTable == main.Name || i < 0 {
		return ""
	}
	st := in.Tables[i]
	return "Findings are from the " + count(st.Rows) + " " + plural(st.Noun, st.Rows) + " of " + tableWords(st.Name) + " only."
}

func fillCode(tmpl string, slots []Slot) string {
	return anyBraces.ReplaceAllStringFunc(tmpl, func(m string) string {
		if i := slices.IndexFunc(slots, func(s Slot) bool { return "{"+s.Name+"}" == m }); i >= 0 {
			return slots[i].Phrase
		}
		return m
	})
}

// mainRange is the span of the main table's dates and of the tables that record facts about its rows, such as the
// transactions of the accounts or the sessions of the subscribers; a main table with no dates reads the span of the
// family.
func mainRange(main Table, tables []Table) string {
	if main.From == "" || main.To == "" {
		return familyRange(tables)
	}
	span := []Table{main}
	names := refNames(main)
	for _, t := range tables {
		if t.Name != main.Name && slices.ContainsFunc(t.Columns, func(c Column) bool { return slices.Contains(names, c.Name) }) {
			span = append(span, t)
		}
	}
	return familyRange(span)
}

func familyRange(tables []Table) string {
	from, to := "", ""
	for _, t := range tables {
		if t.From != "" && (from == "" || t.From < from) {
			from = t.From
		}
		if t.To > to {
			to = t.To
		}
	}
	return monthRange(from, to)
}

// othersPhrase names the other tables, the largest first and up to listed of them with their rows, then the outside
// tables the owner accepted.
func othersPhrase(in *Inputs, main Table, listed int) string {
	var others []Table
	for _, t := range in.Tables {
		if t.Name != main.Name {
			others = append(others, t)
		}
	}
	slices.SortStableFunc(others, func(a, b Table) int { return compareRows(b, a) })
	var parts []string
	if len(others) > 0 {
		parts = append(parts, tablesPhrase(others, listed))
	}
	if len(in.Outside) > 0 {
		var nouns []string
		for _, o := range in.Outside[:min(maxOutside, len(in.Outside))] {
			nouns = append(nouns, o.Noun)
		}
		parts = append(parts, count(int64(len(in.Outside)))+" outside "+plural("table", int64(len(in.Outside)))+": "+joinAnd(nouns))
	}
	return strings.Join(parts, "; and ")
}

func tablesPhrase(others []Table, listed int) string {
	head := count(int64(len(others))) + " more " + plural("table", int64(len(others)))
	if listed == 0 {
		return head
	}
	var named []string
	for _, t := range others[:min(listed, len(others))] {
		named = append(named, plural(t.Noun, t.Rows)+" ("+count(t.Rows)+")")
	}
	if rest := len(others) - len(named); rest > 0 {
		named = append(named, count(int64(rest))+" more")
	}
	return head + ": " + joinAnd(named)
}

// domainLine says what CEAP reads the data as and what that rests on.
func domainLine(in *Inputs, withFrom bool) string {
	d := in.Domain
	if !withFrom {
		d.From = nil
	}
	switch d.State {
	case DomainPicked, DomainOwner:
		line := "It reads this as " + d.Title
		if d.Place != "" {
			line += " in " + d.Place
		}
		if in.Role == "" {
			return line + fromPhrase(d.From) + "."
		}
		return line + fromPhrase(d.From) + ", and you as the " + strings.ReplaceAll(in.Role, "_", " ") + "."
	case DomainOther:
		if in.Pack != "" {
			return "CEAP reads this with the " + upperFirst(in.Pack) + " pack, " + packFrom(in.PackConfirmed) + ", and has no industry practice for it yet."
		}
		if m := lacksSignals.FindStringSubmatch(d.Reason); m != nil {
			return "It looks like " + m[1] + " but lacks some of their columns, so CEAP uses no industry practice for it."
		}
		return "CEAP reads this as other data" + fromPhrase(d.From) + ", so it uses no industry practice."
	}
	return "CEAP does not recognise this kind of data yet: its columns have no meanings."
}

// lacksSignals reads the domain step's reason when the data is close to a domain but misses some of its signals.
var lacksSignals = regexp.MustCompile(`^its data lacks the signals of (.+?) \(`)

func packFrom(confirmed bool) string {
	if confirmed {
		return "which you confirmed"
	}
	return "from the data itself"
}

func upperFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func fromPhrase(from []string) string {
	if len(from) == 0 {
		return ""
	}
	var the []string
	for _, f := range from {
		the = append(the, "the "+f)
	}
	return " (from " + joinAnd(the) + ")"
}

// analysedTemplate is the code Analysed text that fits its budget: it names fewer other tables until it fits, then
// leaves the domain's columns to the fold.
func analysedTemplate(in *Inputs, main Table) Fact {
	fits := func(f Fact) bool { return analysedWords(f.Text, in.Domain.State) <= Budgets[SectionAnalysed] }
	for _, withFrom := range []bool{true, false} {
		for listed := maxListed; listed >= 0; listed-- {
			if f := analysedFact(in, main, listed, withFrom); fits(f) || !withFrom && listed == 0 {
				return f
			}
		}
	}
	return Fact{}
}

// versionLine names the main table's version and when the stored sections were written.
func versionLine(in *Inputs, main Table, written time.Time, current int) string {
	name := versionName(in, main)
	if current != 0 && current != main.Version {
		return "Written for " + name + " version " + count(int64(main.Version)) + "; version " + count(int64(current)) + " is being read."
	}
	return "Written for " + name + " version " + count(int64(main.Version)) + ", " + written.UTC().Format(writtenClock) + " UTC. Built, Runs and Cost: now."
}

// versionName names the main table after its family, unless the family's name already ends with the table's words.
func versionName(in *Inputs, main Table) string {
	if main.Name == in.Family && len(in.Tables) <= 1 {
		return in.Name
	}
	_, rest, _ := strings.Cut(main.Name, "_")
	words := strings.ReplaceAll(rest, "_", " ")
	if words == "" || strings.HasSuffix(strings.ToLower(in.Name), strings.ToLower(words)) {
		return in.Name
	}
	return in.Name + " " + words
}

// tableWords is a table's id in words, as a brief names a table: weather_central_park reads "weather central park".
func tableWords(name string) string { return strings.ReplaceAll(name, "_", " ") }
