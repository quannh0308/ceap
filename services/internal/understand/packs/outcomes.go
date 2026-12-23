package packs

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

const (
	StateCanLearn = "can_learn"
	StateMissing  = "missing"
	StateRefused  = "refused"

	ViaApp      = "app"
	ViaAccounts = "accounts"
	ViaRefused  = "refused"
	ViaEvents   = "events"

	OneEventShare = 0.95
)

// Column is one tagged column a template can read: its pack role and how many distinct values it holds.
type Column struct {
	Name     string
	Role     string
	Distinct int64
}

// TableFacts is what a template reads from one table of the family.
type TableFacts struct {
	Dataset string
	Rows    int64
	Columns []Column
}

// Answer is one outcome template in the state the family's data allows.
type Answer struct {
	Pack, Name, Label, Entity string
	State, Reason, Next       string
	Via, App, Dataset, Flag   string
	Missing                   string
}

func (t TableFacts) column(role string) (Column, bool) {
	i := slices.IndexFunc(t.Columns, func(c Column) bool { return c.Role == role })
	if i < 0 {
		return Column{}, false
	}
	return t.Columns[i], true
}

func (t TableFacts) has(roles []string) bool {
	for _, r := range roles {
		if _, ok := t.column(r); !ok {
			return false
		}
	}
	return true
}

// Outcomes returns each active pack's outcome templates in their state on the family's tables.
func Outcomes(active []Pack, tables []TableFacts) []Answer {
	var out []Answer
	for ip := range active {
		p := &active[ip]
		for io := range p.Outcomes {
			out = append(out, judge(p, &p.Outcomes[io], tables))
		}
	}
	return out
}

func judge(p *Pack, o *Outcome, tables []TableFacts) Answer {
	a := Answer{Pack: p.ID(), Name: o.Name, Label: o.Label, Entity: o.Entity, Via: o.Learn.Via, App: o.Learn.App}
	t, missing := findTable(p, o, tables)
	if missing != "" {
		a.State, a.Missing = StateMissing, missing
		named := strings.ReplaceAll(missing, "_", " ")
		a.Reason = "needs " + named
		a.Next = "Load " + named + " and confirm it"
		return a
	}
	a.Dataset = t.Dataset
	if reason := refuse(o, t); reason != "" {
		a.State, a.Reason, a.Next = StateRefused, reason, "Nothing to do: this label cannot be tested fairly on this data"
		return a
	}
	switch o.Learn.Via {
	case ViaApp:
		a.Flag = flagColumn(p, o, t)
		a.State, a.Next = StateCanLearn, "Install the "+AppTitle(o.Learn.App)+" app"
		a.Reason = fmt.Sprintf("the %s column labels every %s", a.Flag, o.Entity)
	case ViaAccounts:
		a.State, a.Missing = StateMissing, "the account outcome path"
		a.Reason = fmt.Sprintf("CEAP does not learn this on %ss yet", o.Entity)
		a.Next = "Not built yet"
	case ViaEvents:
		a.State = StateCanLearn
		a.Reason = fmt.Sprintf("the event rows name a %s and an event type, and the complaints have a time", o.Entity)
		a.Next = "Describe a goal on " + o.Entity + "s to learn it"
	}
	return a
}

func refuse(o *Outcome, t TableFacts) string {
	if o.Learn.Via == ViaRefused {
		return o.Refused
	}
	if _, dated := t.column(o.Dated); o.Dated != "" && !dated {
		return o.Refused
	}
	if o.Name != "dormant-account" || t.Rows == 0 {
		return ""
	}
	acct, _ := t.column("account")
	if float64(acct.Distinct) >= OneEventShare*float64(t.Rows) {
		return fmt.Sprintf("each account has 1 transaction (%s accounts in %s rows), so no account has a later transaction to predict", formatCount(min(acct.Distinct, t.Rows)), formatCount(t.Rows))
	}
	return ""
}

func findTable(p *Pack, o *Outcome, tables []TableFacts) (first TableFacts, missing string) {
	byTable := map[string][]string{}
	var order []string
	for _, need := range o.Needs {
		table, role, _ := strings.Cut(need, ".")
		if _, seen := byTable[table]; !seen {
			order = append(order, table)
		}
		byTable[table] = append(byTable[table], role)
	}
	for i, name := range order {
		roles := byTable[name]
		if tr, ok := tableRole(p, name); ok {
			roles = append(slices.Clone(tr.Needs), roles...)
		}
		j := slices.IndexFunc(tables, func(t TableFacts) bool { return t.has(roles) })
		if j < 0 {
			return TableFacts{}, describeMissing(p, name, roles, tables)
		}
		if i == 0 {
			first = tables[j]
		}
	}
	return first, ""
}

func tableRole(p *Pack, name string) (TableRole, bool) {
	i := slices.IndexFunc(p.Tables, func(t TableRole) bool { return t.Name == name })
	if i < 0 {
		return TableRole{}, false
	}
	return p.Tables[i], true
}

func describeMissing(p *Pack, table string, roles []string, tables []TableFacts) string {
	tr, _ := tableRole(p, table)
	noun := cmp.Or(tr.Noun, table)
	for _, t := range tables {
		if len(tr.Needs) == 0 || !t.has(tr.Needs) {
			continue
		}
		for _, r := range roles {
			if _, has := t.column(r); !has {
				return fmt.Sprintf("%s %s column on the %s table", article(words(r)), words(r), noun)
			}
		}
	}
	return fmt.Sprintf("%s %s table", article(noun), noun)
}

func flagColumn(p *Pack, o *Outcome, t TableFacts) string {
	for _, need := range o.Needs {
		_, role, _ := strings.Cut(need, ".")
		if r, ok := p.Role(role); ok && r.Kind == "flag" {
			c, _ := t.column(role)
			return c.Name
		}
	}
	return ""
}

func article(word string) string {
	if word != "" && strings.ContainsRune("aeiou", rune(word[0])) {
		return "an"
	}
	return "a"
}

func words(role string) string { return strings.ReplaceAll(role, "_", " ") }

// AppTitle names an app id in plain words, such as Fraud check for fraud-check.
func AppTitle(id string) string {
	parts := strings.Split(id, "-")
	if len(parts) > 0 && parts[0] != "" {
		parts[0] = strings.ToUpper(parts[0][:1]) + parts[0][1:]
	}
	return strings.Join(parts, " ")
}

func formatCount(n int64) string {
	s := strconv.FormatInt(n, 10)
	for i := len(s) - 3; i > 0 && s[i-1] != '-'; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
