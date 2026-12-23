package packs

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const (
	MinScore  = 0.3
	MinMargin = 0.15
	// LabelWeight is what a two-value column counts when its name matches a pack's label role, against 1 for a name match.
	LabelWeight = 3
	MaxOffers   = 2
)

// Evidence is one column as pack suggestion reads it: its name and whether it holds two values, as a label does.
type Evidence struct {
	Name      string
	TwoValued bool
}

type Score struct {
	Pack    string
	Matched int
	Columns int
	Share   float64
	Labels  []string
}

// Offer is a pack the page offers with its reason when no pack wins by the margin.
type Offer struct {
	Pack   string
	Reason string
}

type Suggestion struct {
	Pack   string
	Reason string
	Scores []Score
	Offers []Offer
	// Closest is the best pack below the match bar when none passes it: the family reads general and says so.
	Closest *Offer
}

func Plain(name string) string {
	return strings.NewReplacer("_", "", " ", "", "-", "").Replace(strings.ToLower(name))
}

// Named reads columns by their names only.
func Named(names ...string) []Evidence {
	out := make([]Evidence, 0, len(names))
	for _, n := range names {
		out = append(out, Evidence{Name: n})
	}
	return out
}

func Suggest(all map[string]Pack, columns []Evidence) (Suggestion, bool) {
	latest := Latest(all)
	weight := len(columns)
	for _, c := range columns {
		if c.TwoValued && anyLabel(latest, Plain(c.Name)) {
			weight += LabelWeight - 1
		}
	}
	var scores []Score
	for name := range latest {
		p := latest[name]
		if p.Name == "general" || len(columns) == 0 {
			continue
		}
		scores = append(scores, scorePack(&p, columns, weight))
	}
	slices.SortFunc(scores, func(a, b Score) int { return cmp.Or(cmp.Compare(b.Share, a.Share), cmp.Compare(a.Pack, b.Pack)) })
	s := Suggestion{Scores: scores}
	if len(scores) == 0 || scores[0].Share < MinScore || len(scores) > 1 && scores[0].Share-scores[1].Share < MinMargin {
		s.Offers = offerTop(all, scores)
		if len(s.Offers) == 0 && len(scores) > 0 && scores[0].Matched > 0 {
			s.Closest = &Offer{Pack: scores[0].Pack, Reason: describeScore(all, scores[0])}
		}
		return s, false
	}
	s.Pack, s.Reason = scores[0].Pack, describeScore(all, scores[0])
	return s, true
}

func scorePack(p *Pack, columns []Evidence, weight int) Score {
	sc := Score{Pack: p.ID(), Columns: len(columns)}
	points := 0
	for _, c := range columns {
		plain := Plain(c.Name)
		switch {
		case c.TwoValued && p.isLabel(plain):
			sc.Matched++
			sc.Labels = append(sc.Labels, c.Name)
			points += LabelWeight
		case matchesPack(p, plain):
			sc.Matched++
			points++
		}
	}
	sc.Share = float64(points) / float64(weight)
	return sc
}

func describeScore(all map[string]Pack, sc Score) string {
	out := fmt.Sprintf("%d of %d columns match the %s pack", sc.Matched, sc.Columns, all[sc.Pack].Name)
	if len(sc.Labels) > 0 {
		words := make([]string, len(sc.Labels))
		for i, l := range sc.Labels {
			words[i] = LabelWords(l)
		}
		out += fmt.Sprintf(", and %s reads as its label", strings.Join(words, " and "))
		if len(sc.Labels) > 1 {
			out = strings.TrimSuffix(out, " reads as its label") + " read as its labels"
		}
	}
	return out
}

var (
	flagName  = regexp.MustCompile(`^(?:is|has|was)[_ ]+(.+)$`)
	camelHump = regexp.MustCompile(`([a-z0-9])([A-Z])`)
)

// LabelWords names a label column in words by its own shape: a yes-or-no flag such as is_fraud reads "the fraud
// flag", any other column such as churned reads "the churned column"; isFraud reads as is_fraud does.
func LabelWords(column string) string {
	column = strings.ToLower(camelHump.ReplaceAllString(column, "${1}_${2}"))
	if m := flagName.FindStringSubmatch(column); m != nil {
		return "the " + strings.ReplaceAll(m[1], "_", " ") + " flag"
	}
	return "the " + strings.ReplaceAll(column, "_", " ") + " column"
}

func offerTop(all map[string]Pack, scores []Score) []Offer {
	var out []Offer
	for _, sc := range scores {
		if sc.Matched > 0 && sc.Share >= MinScore && len(out) < MaxOffers {
			out = append(out, Offer{Pack: sc.Pack, Reason: describeScore(all, sc)})
		}
	}
	return out
}

// Latest keeps the newest version of each pack; older versions stay loadable for the choices that name them.
func Latest(all map[string]Pack) map[string]Pack {
	out := map[string]Pack{}
	for id := range all {
		p := all[id]
		if cur, ok := out[p.Name]; !ok || compareVersions(p.Version, cur.Version) > 0 {
			out[p.Name] = p
		}
	}
	return out
}

func compareVersions(a, b string) int {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := range max(len(pa), len(pb)) {
		x, y := 0, 0
		if i < len(pa) {
			x, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			y, _ = strconv.Atoi(pb[i])
		}
		if c := cmp.Compare(x, y); c != 0 {
			return c
		}
	}
	return 0
}

func anyLabel(packs map[string]Pack, plainName string) bool {
	for name := range packs {
		if p := packs[name]; p.isLabel(plainName) {
			return true
		}
	}
	return false
}

// isLabel says whether a column name matches one of the pack's flag roles, the roles a label column plays.
func (p *Pack) isLabel(plainName string) bool {
	return slices.ContainsFunc(p.Roles, func(r Role) bool { return r.Kind == "flag" && r.Matches(plainName) })
}

func matchesPack(p *Pack, plainName string) bool {
	for _, sig := range p.Signals {
		if strings.Contains(plainName, sig) {
			return true
		}
	}
	return slices.ContainsFunc(p.Roles, func(r Role) bool { return r.Matches(plainName) })
}

// Choose is the packs a family reads: the confirmed choice, else general and the pack the evidence suggests, never shop by default.
func Choose(all map[string]Pack, confirmed []string, columns []Evidence) []string {
	if len(confirmed) > 0 {
		return slices.Clone(confirmed)
	}
	out := slices.Clone(Defaults)
	if s, ok := Suggest(all, columns); ok {
		out = append(out, s.Pack)
	}
	return out
}
