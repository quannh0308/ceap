package api

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"

	"github.com/quannh0308/ceap/services/internal/understand/cube"
	"github.com/quannh0308/ceap/services/internal/understand/home"
	"github.com/quannh0308/ceap/services/internal/understand/writeup"
)

const weatherAnswer = "weather_rides"

// usedBy is what other families read from this one: the taxi families whose pickup zones a zone lookup names, and
// the weather answer a taxi family got from this family's daily weather. A family that lends nothing gets nothing.
func (s *Server) usedBy(ctx context.Context, f home.Family) []writeup.Statement {
	weather, _ := cube.CandidateByID(cube.SourceWeather)
	lends := slices.ContainsFunc(f.Members, func(m home.Member) bool { return m.Dataset == weather.Dataset })
	zones := s.zoneMember(ctx, f)
	if (!lends && zones == "") || s.deps.Catalog == nil {
		return nil
	}
	mains, err := s.readyFamilies(ctx)
	if err != nil {
		slog.WarnContext(ctx, "list the families failed, the brief says nothing of who reads this one", "family", f.ID, "error", err)
		return nil
	}
	var named []string
	var best *weatherUse
	trips := s.tripFamilies(ctx, f.ID, mains)
	for i := range trips {
		g := &trips[i]
		if zones != "" && g.plan.Place != "" && s.readsZones(ctx, zones, g.plan.Place) {
			named = append(named, g.family.Name)
		}
		if u, ok := s.weatherUse(ctx, g.family); lends && ok && (best == nil || u.days > best.days) {
			best = &u
		}
	}
	var out []writeup.Statement
	if zones != "" && len(named) > 0 {
		out = append(out, s.zonesStatement(f, zones, named))
	}
	if best != nil {
		out = append(out, best.statement())
	}
	return out
}

type tripFamily struct {
	family home.Family
	plan   cube.Plan
}

// tripFamilies are the ready families other than self whose story member holds trips.
func (s *Server) tripFamilies(ctx context.Context, self string, mains []string) []tripFamily {
	var out []tripFamily
	for _, id := range mains {
		if id == self {
			continue
		}
		g, _, err := s.loadFamily(ctx, id)
		if err != nil {
			continue
		}
		if p, ok, err := s.storyMember(ctx, g); err == nil && ok && p.Shape == cube.ShapeTrip {
			out = append(out, tripFamily{g, p})
		}
	}
	return out
}

// zoneMember is the family's member that a taxi family's pickup place can join as its zone lookup, or "".
func (s *Server) zoneMember(ctx context.Context, f home.Family) string {
	if s.deps.Datasets == nil {
		return ""
	}
	for _, m := range f.Members {
		d, err := s.deps.Datasets.GetLatestDataset(ctx, m.Dataset)
		if err != nil || len(d.Schema.EntityKey) != 1 {
			continue
		}
		if _, ok := zoneLookupKey(&d, "pu_"+d.Schema.EntityKey[0]); ok {
			return m.Dataset
		}
	}
	return ""
}

func (s *Server) readsZones(ctx context.Context, zones, place string) bool {
	d, err := s.deps.Datasets.GetLatestDataset(ctx, zones)
	if err != nil {
		return false
	}
	_, ok := zoneLookupKey(&d, place)
	return ok
}

func (s *Server) zonesStatement(f home.Family, zones string, named []string) writeup.Statement {
	slices.Sort(named)
	t := f.Table(zones)
	boroughs := int64(0)
	if c, ok := t.Column("borough"); ok {
		boroughs = c.DistinctCount
	}
	who := strings.Join(named, ", ")
	if len(named) > 3 {
		who = strings.Join(named[:3], ", ") + fmt.Sprintf(" and %d more", len(named)-3)
	}
	text := fmt.Sprintf("A lookup of %s zones in %d boroughs, not data to learn from: CEAP names the pickup zones of %d taxi families with it (%s).",
		strconv.FormatInt(t.Rows, 10), boroughs, len(named), who)
	return writeup.Statement{ID: "used_by", Text: text, Unit: cube.UnitCount, Value: float64(len(named)), Link: "#story"}
}

// weatherUse is one taxi family's checked answer on rides on snow or rain weekdays.
type weatherUse struct {
	family       string
	days         float64
	what         string
	rides, speed float64
}

func (s *Server) weatherUse(ctx context.Context, g home.Family) (weatherUse, bool) {
	qs, err := s.familyQuestions(ctx, g)
	if err != nil {
		return weatherUse{}, false
	}
	for i := range qs.Asked {
		a := &qs.Asked[i]
		if a.Id != weatherAnswer || a.Readiness != "ready" {
			continue
		}
		for _, c := range []struct{ key, what string }{{"snow", "snow"}, {"rain", "rain"}} {
			n := a.Numbers
			if days := n[c.key+"_days"]; days > 0 {
				what := fmt.Sprintf("%s mm of %s or more", strconv.FormatFloat(n[c.key+"_mm"], 'f', -1, 64), c.what)
				return weatherUse{family: g.Name, days: days, what: what, rides: n[c.key+"_rides"], speed: n[c.key+"_speed"]}, true
			}
		}
	}
	return weatherUse{}, false
}

func (u weatherUse) statement() writeup.Statement {
	text := fmt.Sprintf("%s reads this daily weather: on its %s weekdays with %s, rides were %s and trip speed %s against dry weekdays of the same month.",
		u.family, strconv.FormatFloat(u.days, 'f', 0, 64), u.what, signedPct(u.rides), signedPct(u.speed))
	return writeup.Statement{ID: "used_by_weather", Text: text, Unit: cube.UnitShare, Value: u.rides, Link: "#story"}
}

func signedPct(v float64) string {
	s := strconv.FormatFloat(v, 'f', 1, 64) + "%"
	if v > 0 {
		return "+" + s
	}
	return s
}
