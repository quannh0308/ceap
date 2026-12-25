// Package finders picks the models that fit one dataset version from its shape, history and volume, and says in one
// line why each other model does not run.
package finders

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
)

// Finder names, as the API's FinderName enum and the Glue jobs ceap-<stage>-find-<name> spell them.
const (
	Forecast  = "forecast"
	Segments  = "segments"
	Anomalies = "anomalies"
	Changes   = "changes"
)

// The shape rules of Requirement 1.1.
const (
	ModelWeeks    = 20
	BaselineWeeks = 8
	MinEntities   = 30
	EntityRows    = 20
	ChangePoints  = 24
	SeriesRows    = 20
	hoursPerWeek  = 24 * 7
)

// All is every finder in the order the machine runs and the model page lists them.
var All = []string{Forecast, Segments, Anomalies, Changes}

// entityNames are tried in order, so a card column wins over the user who holds it; within one name the column
// with the most values wins, so card_index (a card's number per user) loses to the card itself.
var entityNames = []*regexp.Regexp{
	regexp.MustCompile(`(?i)card`),
	regexp.MustCompile(`(?i)customer|subscriber|client|account|name_?orig`),
	regexp.MustCompile(`(?i)user`),
}

// Skip is one finder that does not run, or one half of the anomaly finder, with its one-line reason.
type Skip struct {
	Finder string `json:"finder"`
	Reason string `json:"reason"`
}

// Input is what PickFinders reads about one version: its profiled table, its cube plan and the cube's cell count.
type Input struct {
	Table business.Table
	Plan  cube.Plan
	Cells int64
}

// Picked is the finder list the machine runs and the reasons for the rest. Baseline is the forecast's label when
// the history is long enough for the baseline only.
type Picked struct {
	Dataset       string       `json:"dataset"`
	Version       int          `json:"version"`
	Shape         string       `json:"shape"`
	Rows          int64        `json:"rows"`
	Cells         int64        `json:"cells"`
	Weeks         int          `json:"weeks"`
	Run           []string     `json:"run"`
	Baseline      string       `json:"baseline,omitempty"`
	TimeAnomaly   bool         `json:"timeAnomaly"`
	EntityAnomaly bool         `json:"entityAnomaly"`
	Entity        string       `json:"entity,omitempty"`
	EntityKind    string       `json:"entityKind,omitempty"`
	Personal      bool         `json:"personal"`
	Profiles      bool         `json:"profiles"`
	Skips         []Skip       `json:"skips"`
	NotRun        []Skip       `json:"notRun"`
	CubePlan      cube.Plan    `json:"cubePlan"`
	Label         string       `json:"label,omitempty"`
	LabelValue    string       `json:"labelValue,omitempty"`
	Code          string       `json:"code,omitempty"`
	ProfilePlan   *ProfilePlan `json:"profilePlan,omitempty"`
	// FamilyProfile is the family's customer table to profile besides the story table, when the story is another table.
	FamilyProfile *FamilyProfile `json:"familyProfile,omitempty"`
	entities      int64
	// noTime says why the finders read no time on this table, by the columns it has.
	noTime string
}

// PlanOf is the cube plan the finders read for one table: its own shape, else the customer snapshot its label makes,
// as the story member reads subscribers with a churn flag beside their sessions and complaints.
func PlanOf(t business.Table) cube.Plan {
	if p, ok := cube.BuildPlan(t); ok {
		return p
	}
	p, _ := cube.LabelPlan(t)
	return p
}

// Pick applies the shape rules to one version. A table with no shape runs no finder.
func Pick(in Input) Picked {
	p := Picked{Dataset: in.Plan.Dataset, Version: in.Plan.Version, Shape: in.Plan.Shape, Rows: in.Table.Rows, Cells: in.Cells, Run: []string{}, Skips: []Skip{}}
	if p.Dataset == "" {
		p.Dataset, p.Version = in.Table.Dataset, in.Table.Version
	}
	if in.Plan.Shape == "" {
		for _, f := range All {
			p.skip(f, "No "+words(f)+": the columns fit no trip, customer, transaction, log or measurement shape.")
		}
		p.NotRun = notRun(p)
		return p
	}
	p.noTime = noTimeWords(in.Table)
	hours, timed := history(in.Table, in.Plan)
	p.Weeks = int(hours / hoursPerWeek)
	if in.Plan.Shape == cube.ShapeMeasure {
		p.pickMeasure(timed, in.Plan)
		p.addPlans(in.Table, in.Plan)
		p.NotRun = notRun(p)
		return p
	}
	p.pickEntity(in.Table, in.Plan)
	p.pickForecast(timed)
	p.pickSegments()
	p.pickAnomalies(timed, hours)
	p.pickChanges(timed)
	p.Profiles = slices.Contains(p.Run, Segments) || p.EntityAnomaly
	p.addPlans(in.Table, in.Plan)
	p.NotRun = notRun(p)
	return p
}

// notRun is one skip record per finder that does not run, its reasons joined; the machine stores each as a run record.
func notRun(p Picked) []Skip {
	out := []Skip{}
	for _, f := range All {
		if slices.Contains(p.Run, f) {
			continue
		}
		var why []string
		for _, s := range p.Skips {
			if s.Finder == f {
				why = append(why, s.Reason)
			}
		}
		out = append(out, Skip{Finder: f, Reason: strings.Join(why, " ")})
	}
	return out
}

func (p *Picked) skip(finder, reason string) {
	p.Skips = append(p.Skips, Skip{Finder: finder, Reason: reason})
}

func (p *Picked) pickForecast(timed bool) {
	switch {
	case !timed:
		p.skip(Forecast, "No forecast: "+p.noTime+".")
	case p.Weeks < BaselineWeeks:
		p.skip(Forecast, fmt.Sprintf("No forecast: %s of data, a forecast needs %d.", weeks(p.Weeks), BaselineWeeks))
	default:
		p.Run = append(p.Run, Forecast)
		if p.Weeks < ModelWeeks {
			p.Baseline = fmt.Sprintf("Baseline only: %s of data, a model needs %d.", weeks(p.Weeks), ModelWeeks)
		}
	}
}

func (p *Picked) pickSegments() {
	n := p.entities
	switch {
	case p.Entity == "":
		p.skip(Segments, "No groups: this data has no zone, card, customer or template to group.")
	case n < MinEntities:
		p.skip(Segments, fmt.Sprintf("No groups: %d %ss, groups need at least %d.", n, p.EntityKind, MinEntities))
	case p.Shape != cube.ShapeSnapshot && p.Rows/n < EntityRows:
		p.skip(Segments, fmt.Sprintf("No groups: about %s rows per %s, groups need %d.", perEntity(p.Rows, n), p.EntityKind, EntityRows))
	default:
		p.Run = append(p.Run, Segments)
	}
}

func (p *Picked) pickAnomalies(timed bool, hours float64) {
	days := math.Max(hours/24, 1)
	perDay := int64(float64(p.Rows) / days)
	switch {
	case !timed:
		p.skip(Anomalies, "No unusual days: "+p.noTime+".")
	case perDay < SeriesRows:
		p.skip(Anomalies, fmt.Sprintf("No unusual days: about %d rows a day, a series needs %d.", perDay, SeriesRows))
	default:
		p.TimeAnomaly = true
	}
	switch {
	case p.Entity == "" || p.entities < MinEntities:
		p.skip(Anomalies, fmt.Sprintf("No unusual entities: the data needs at least %d zones, cards, customers or templates.", MinEntities))
	case p.Shape != cube.ShapeSnapshot && p.Rows/p.entities < EntityRows:
		p.skip(Anomalies, fmt.Sprintf("No unusual entities: about %s rows per %s, a profile needs %d.", perEntity(p.Rows, p.entities), p.EntityKind, EntityRows))
	default:
		p.EntityAnomaly = true
	}
	if p.TimeAnomaly || p.EntityAnomaly {
		p.Run = append(p.Run, Anomalies)
	}
}

func (p *Picked) pickChanges(timed bool) {
	switch {
	case !timed:
		p.skip(Changes, "No change finder: "+p.noTime+".")
	case p.Weeks < ChangePoints:
		p.skip(Changes, fmt.Sprintf("No change finder: %s of data, it needs %d.", weeks(p.Weeks), ChangePoints))
	default:
		p.Run = append(p.Run, Changes)
	}
}

// pickMeasure applies the shape rules to readings over time: each element is one daily series, so the forecast,
// the unusual days and the change finder read values, not row counts; groups need a profile per place.
func (p *Picked) pickMeasure(timed bool, plan cube.Plan) {
	p.pickForecast(timed)
	switch {
	case plan.Places <= 1:
		p.skip(Segments, fmt.Sprintf("No groups: the readings come from %d %s, groups need at least %d.", max(plan.Places, 1), placeWord(plan.Places), MinEntities))
	default:
		p.skip(Segments, "No groups: CEAP keeps no profile per station yet.")
	}
	if timed {
		p.TimeAnomaly = true
		p.Run = append(p.Run, Anomalies)
	} else {
		p.skip(Anomalies, "No unusual days: "+p.noTime+".")
	}
	p.pickChanges(timed)
}

// noTimeWords says why a table gives the finders no time to read, true to its columns: no time column at all, or
// date columns that each mark one moment of a row (when a subscriber joined or left), not readings over time.
func noTimeWords(t business.Table) string {
	var dates []string
	for i := range t.Columns {
		ty := strings.ToLower(t.Columns[i].Type)
		if strings.Contains(ty, "date") || strings.Contains(ty, "timestamp") {
			dates = append(dates, strings.ReplaceAll(t.Columns[i].Name, "_", " "))
		}
	}
	if len(dates) == 0 {
		return "this data has no time column"
	}
	return fmt.Sprintf("its date columns (%s) each mark one moment of a row, not a series of events over time", strings.Join(dates, ", "))
}

func placeWord(n int64) string {
	if n > 1 {
		return "stations"
	}
	return "station"
}

// pickEntity names the entity the groups and the entity anomalies read, and whether its key is personal: a card or a
// customer points at a person, a zone or a template does not, even when the profile masks a zone id.
func (p *Picked) pickEntity(t business.Table, plan cube.Plan) {
	col, kind := entityColumn(t, plan)
	c, ok := t.Column(col)
	if col == "" || !ok {
		return
	}
	p.Entity, p.EntityKind, p.entities = col, kind, max(c.DistinctCount, 1)
	p.Personal = PersonalProfiles(plan.Shape)
}

// PersonalProfiles says whether a table of this shape keeps its entity profiles in the personal store: every entity
// but a trip table's zone and a log table's template points at a person. A recipe job reads the shared lake only, so a
// recipe that reads such profiles cannot run.
func PersonalProfiles(shape string) bool {
	return shape != cube.ShapeTrip && shape != cube.ShapeLog
}

func entityColumn(t business.Table, plan cube.Plan) (col, kind string) {
	switch plan.Shape {
	case cube.ShapeTrip:
		return plan.Place, "zone"
	case cube.ShapeLog:
		return plan.Template, "template"
	case cube.ShapeTransaction:
		col = namedEntity(t, plan)
		return col, entityKind(col)
	case cube.ShapeSnapshot:
		if len(t.Key) > 0 {
			return t.Key[0], "customer"
		}
		return namedEntity(t, plan), "customer"
	}
	return "", ""
}

// entityKind names what one entity of a transaction table is, from its column name.
func entityKind(col string) string {
	switch c := strings.ToLower(col); {
	case strings.Contains(c, "card"):
		return "card"
	case strings.Contains(c, "account"):
		return "account"
	case strings.Contains(c, "orig"):
		return "sender"
	}
	return "customer"
}

// namedEntity picks the entity column: within one name, an id column wins over a plain one (account_id, the own
// account, over account, the other side), then the column with the most values, then the shorter name.
func namedEntity(t business.Table, plan cube.Plan) string {
	better := func(a dataset.ColumnProfile, best string, most int64) bool {
		aID, bID := strings.HasSuffix(a.Name, "_id"), strings.HasSuffix(best, "_id")
		switch {
		case best == "":
			return a.DistinctCount > 1
		case aID != bID:
			return aID
		case a.DistinctCount != most:
			return a.DistinctCount > most
		}
		return len(a.Name) < len(best)
	}
	for _, re := range entityNames {
		best, most := "", int64(1)
		for i := range t.Columns {
			c := t.Columns[i]
			if c.Name != plan.Time && c.Name != plan.Outcome && c.Name != plan.Card && re.MatchString(c.Name) && better(c, best, most) {
				best, most = c.Name, c.DistinctCount
			}
		}
		if best != "" {
			return best
		}
	}
	if len(t.Key) > 0 {
		return t.Key[0]
	}
	return ""
}

// history is the hours the time column spans; an index time counts one step as one hour, as PaySim's step does.
func history(t business.Table, plan cube.Plan) (hours float64, ok bool) {
	c, found := t.Column(plan.Time)
	if plan.Time == "" || !found || c.Min == nil || c.Max == nil {
		return 0, false
	}
	if plan.TimeKind == cube.TimeIndex {
		lo, errLo := strconv.ParseFloat(*c.Min, 64)
		hi, errHi := strconv.ParseFloat(*c.Max, 64)
		return hi - lo + 1, errLo == nil && errHi == nil
	}
	if plan.TimeKind == cube.TimeDayNumber {
		days := cube.SpanDays(t, plan)
		return float64(days) * 24, true
	}
	lo, okLo := day(c.Min)
	hi, okHi := day(c.Max)
	if !okLo || !okHi {
		return 0, true
	}
	return hi.Sub(lo).Hours() + 24, true
}

func day(v *string) (time.Time, bool) {
	if len(*v) < len(time.DateOnly) {
		return time.Time{}, false
	}
	t, err := time.Parse(time.DateOnly, (*v)[:len(time.DateOnly)])
	return t, err == nil
}

// perEntity says rows per entity with one decimal; an estimated distinct count above the rows still reads as 1.
func perEntity(rows, entities int64) string {
	return strconv.FormatFloat(max(float64(rows)/float64(max(entities, 1)), 1), 'f', 1, 64)
}

func weeks(n int) string {
	if n == 1 {
		return "1 week"
	}
	return strconv.Itoa(n) + " weeks"
}

func words(finder string) string {
	switch finder {
	case Segments:
		return "groups"
	case Anomalies:
		return "unusual days or entities"
	case Changes:
		return "change finder"
	}
	return finder
}

// Events the machine and the catch-up send to the API function.
const (
	PickEvent       = "pickFinders"
	CandidatesEvent = "understandCandidates"
)

// Cube states a candidate can be in; CubeNone is a version whose cube step never ran.
const (
	CubeBuilt    = "built"
	CubeBuilding = "building"
	CubeNone     = "none"
)

// Candidate is the story version of one ready family, as the API's understandCandidates event returns it: the newest
// ready version of the family member whose cube tells its story.
type Candidate struct {
	Family  string    `json:"family"`
	Dataset string    `json:"dataset"`
	Version int       `json:"version"`
	Cube    string    `json:"cube"`
	CubeAt  string    `json:"cubeAt,omitempty"`
	Loaded  time.Time `json:"loaded"`
}
