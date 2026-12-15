package packs

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

const (
	MinScore  = 0.3
	MinMargin = 0.15
)

type Score struct {
	Pack    string
	Matched int
	Columns int
	Share   float64
}

type Suggestion struct {
	Pack   string
	Reason string
	Scores []Score
}

func Plain(name string) string {
	return strings.NewReplacer("_", "", " ", "", "-", "").Replace(strings.ToLower(name))
}

func Suggest(all map[string]Pack, columns []string) (Suggestion, bool) {
	var scores []Score
	for id := range all {
		p := all[id]
		if p.Name == "general" || len(columns) == 0 {
			continue
		}
		n := 0
		for _, c := range columns {
			if matchesPack(&p, Plain(c)) {
				n++
			}
		}
		scores = append(scores, Score{Pack: p.ID(), Matched: n, Columns: len(columns), Share: float64(n) / float64(len(columns))})
	}
	slices.SortFunc(scores, func(a, b Score) int { return cmp.Or(cmp.Compare(b.Share, a.Share), cmp.Compare(a.Pack, b.Pack)) })
	s := Suggestion{Scores: scores}
	if len(scores) == 0 || scores[0].Share < MinScore {
		return s, false
	}
	if len(scores) > 1 && scores[0].Share-scores[1].Share < MinMargin {
		return s, false
	}
	top := scores[0]
	s.Pack = top.Pack
	s.Reason = fmt.Sprintf("%d of %d columns match the %s pack", top.Matched, top.Columns, all[top.Pack].Name)
	return s, true
}

func matchesPack(p *Pack, plainName string) bool {
	for _, sig := range p.Signals {
		if strings.Contains(plainName, sig) {
			return true
		}
	}
	return slices.ContainsFunc(p.Roles, func(r Role) bool { return r.Matches(plainName) })
}
