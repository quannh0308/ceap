package pipeline

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/models/brain"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
	"github.com/quannh0308/ceap/services/internal/understand/findings"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

const (
	LaneData     = "Your data"
	LaneRead     = "What CEAP read"
	LaneFound    = "What the models found"
	LanePredict  = "What CEAP can predict"
	LaneProposes = "What CEAP proposes"

	// BrainCron is when the weekly relearn runs, as the brain schedule writes it.
	BrainCron = "cron(0 3 ? * MON *)"

	IconUsers    = "users"
	IconDocument = "document"
	IconChart    = "chart"
	IconGear     = "gear"
	IconSearch   = "search"
	IconChat     = "chat"

	BadgeAI     = "AI"
	BadgePerson = "PERSON"
	BadgeGate   = "GATE"

	deciderRule = "rule"

	modelChampion = "champion"
	modelTraining = "training"
)

// Understanding is what CEAP has stored about a family: the one reader of what CEAP understood.
type Understanding struct {
	Family    home.Family
	Hidden    map[string]bool
	Plan      *cube.Plan
	CubeBuilt bool
	Index     IndexSpan
	Story     *cube.Story
	Asked     int
	Blocking  int
	Sources   []cube.Enriched
	Models    []brain.Model
	// Findings is the stored card of what the models found on the shown version; nil before any finder ran.
	Findings  *findings.Findings
	Accepted  map[string]bool
	Proposals int
	// Tally counts the family's actions by where they stand, as every other page reads them.
	Tally home.Tally
	// TopAction is the title of the top-ranked business action, when the questions made one.
	TopAction string
	// Loaded is when each member's version loaded; CubeAt and AskedAt are when the cube was built and the questions asked.
	Loaded  map[string]time.Time
	CubeAt  string
	AskedAt string
	Now     time.Time
}

// DiagramRun says how a card's step runs: on its own or by a person, what starts it, when it last ran and what runs
// it next, in plain words.
type DiagramRun struct {
	Auto          bool
	Trigger, Next string
	Last          string
}

// DiagramCard is one card of a picture: an icon, a title, one plain line, a badge and the page it links to.
type DiagramCard struct {
	ID, Icon, Title, Line, Badge, Link string
	Dashed                             bool
	EngineerIcon                       string
	EngineerNames                      []string
	Run                                *DiagramRun
}

// DiagramLane is a labelled row of cards; an unordered lane is a set, drawn with no arrows between its cards.
type DiagramLane struct {
	Name      string
	Cards     []DiagramCard
	Unordered bool
}

// DiagramArrow joins two cards, with an optional short label.
type DiagramArrow struct {
	From, To, Label string
}

// Picture is the lanes and arrows of what CEAP understood.
type Picture struct {
	Lanes  []DiagramLane
	Arrows []DiagramArrow
}

var foreignKey = regexp.MustCompile(`^fk_([a-z0-9]+)_(.+)$`)

// tableArrows are the links between the tables, once per pair: the shared key columns, and each column named
// fk_<table>_<column> to the table it names.
func tableArrows(g business.Group) []DiagramArrow {
	var out []DiagramArrow
	seen := map[string]bool{}
	add := func(from, to, label string) {
		pair := min(from, to) + "|" + max(from, to)
		if from == to || seen[pair] {
			return
		}
		seen[pair] = true
		out = append(out, DiagramArrow{From: "t:" + from, To: "t:" + to, Label: label})
	}
	for _, l := range g.Links {
		if !strings.HasPrefix(strings.ToLower(l.Column), "fk_") {
			add(l.From, l.To, JoinWords(l.Column))
		}
	}
	for _, t := range g.Tables {
		for i := range t.Columns {
			m := foreignKey.FindStringSubmatch(strings.ToLower(t.Columns[i].Name))
			if m == nil {
				continue
			}
			if to := tableNamed(g.Tables, m[1]); to != "" {
				add(t.Dataset, to, JoinWords(m[2]))
			}
		}
	}
	return out
}

func tableNamed(tables []business.Table, name string) string {
	for _, t := range tables {
		if t.Dataset == name || strings.HasSuffix(t.Dataset, "_"+name) {
			return t.Dataset
		}
	}
	return ""
}

// DrawUnderstanding lays out the four lanes. Cards only link: no state chip, action title, button, metric or story text.
func DrawUnderstanding(u *Understanding, joined string) Picture {
	var p Picture
	data := DiagramLane{Name: LaneData}
	n := home.FamilyNumbers(u.Family)
	for i, t := range n.Tables {
		data.Cards = append(data.Cards, tableCard(u, t, joined, i))
	}
	for _, a := range tableArrows(u.Family.Group) {
		if !u.Hidden[strings.TrimPrefix(a.From, "t:")] && !u.Hidden[strings.TrimPrefix(a.To, "t:")] {
			p.Arrows = append(p.Arrows, a)
		}
	}
	for i := range u.Sources {
		data.Cards = append(data.Cards, sourceCard(&u.Sources[i]))
		if u.Plan != nil {
			p.Arrows = append(p.Arrows, DiagramArrow{From: "s:" + u.Sources[i].Source.ID, To: "t:" + u.Plan.Dataset, Label: sourceJoin(&u.Sources[i], u.Plan)})
		}
	}
	data.Unordered = len(u.Sources) > 0
	read := readLane(u, &p)
	p.Lanes = append(p.Lanes, data, read, foundLane(u), predictLane(u, &p), proposeLane(u))
	return p
}

// sourceJoin names what an outside source joins on, in plain words: "joins on pickup zone and day".
func sourceJoin(e *cube.Enriched, p *cube.Plan) string {
	var on []string
	if _, ok := e.Source.Join["place"]; ok {
		zone := "zone"
		if c := strings.ToLower(p.Place); strings.HasPrefix(c, "pu") || strings.Contains(c, "pickup") {
			zone = "pickup zone"
		}
		on = append(on, zone)
	}
	if _, ok := e.Source.Join["time"]; ok {
		on = append(on, "day")
	}
	if len(on) == 0 {
		return "joins by key"
	}
	return "joins on " + strings.Join(on, " and ")
}

var finderTitles = map[string]string{findings.Forecast: "Forecast", findings.Segments: "Groups", findings.Anomalies: "Unusual days",
	findings.Changes: "What changed", findings.Ideas: "Ideas tested"}

// foundLane draws one card per finder: passed, failed its check, or skipped with its reason. Before any finder ran it
// is one dashed card that says when they run.
func foundLane(u *Understanding) DiagramLane {
	lane := DiagramLane{Name: LaneFound}
	run := func(last string) *DiagramRun {
		return &DiagramRun{Auto: true, Trigger: "After each load, once the summary is built", Last: last, Next: nextLoad}
	}
	if u.Findings == nil || len(u.Findings.Runs) == 0 {
		lane.Cards = append(lane.Cards, DiagramCard{ID: "f:none", Icon: IconChart, Title: "Models not run yet", Line: "They run after the summary is built", Dashed: true,
			Link: "pipeline", EngineerIcon: "stepfunctions", EngineerNames: []string{MachineUnderstand}, Run: run("")})
		return lane
	}
	for _, r := range u.Findings.Runs {
		c := DiagramCard{ID: "f:" + r.Finder, Icon: IconChart, Title: finderTitles[r.Finder], Line: "Passed its check", Link: "models/" + r.Finder,
			EngineerIcon: "glue", EngineerNames: []string{"find-" + r.Finder + " " + r.RunID}, Run: run(r.At)}
		switch {
		case r.State == findings.StateFailed:
			c.Dashed, c.Line = true, "Last run stopped on an error; it runs again on the next load"
		case r.Skip != "":
			c.Dashed, c.Line = true, Fit(r.Skip, MaxLine)
		case !r.Passed():
			c.Dashed, c.Line = true, "Did not pass its check; not shown"
		}
		lane.Cards = append(lane.Cards, c)
	}
	return lane
}

const (
	nextLoad = "After your next load"
	yourLoad = "Your next load"
	onLoad   = "When you load a new version"
)

func (u *Understanding) loadedAt(id string) string {
	if t, ok := u.Loaded[id]; ok && !t.IsZero() {
		return t.UTC().Format(time.RFC3339)
	}
	return ""
}

func (u *Understanding) latestLoad() string {
	var last time.Time
	for _, t := range u.Loaded {
		if t.After(last) {
			last = t
		}
	}
	if last.IsZero() {
		return ""
	}
	return last.UTC().Format(time.RFC3339)
}

func (u *Understanding) nextRelearn() string {
	next, ok := NextCron(BrainCron, u.Now)
	if !ok || u.Now.IsZero() {
		return CronWords(BrainCron)
	}
	return next.Format("Mon 2 Jan 15:04") + " UTC"
}

func tableCard(u *Understanding, t home.TableNumbers, joined string, n int) DiagramCard {
	if u.Hidden[t.Dataset] {
		return DiagramCard{ID: fmt.Sprintf("t:joined-%d", n), Icon: IconDocument, Title: joined, Line: "Outside your reach"}
	}
	index := IndexSpan{}
	if u.Plan != nil && u.Plan.Dataset == t.Dataset && u.Plan.TimeKind == cube.TimeIndex {
		index = u.Index
	}
	return DiagramCard{ID: "t:" + t.Dataset, Icon: IconDocument, Title: TableTitle(t, index), Line: TableLine(t), Link: "details/tables",
		EngineerIcon: "s3tables", EngineerNames: []string{t.Dataset}, Run: &DiagramRun{Auto: true, Trigger: onLoad, Last: u.loadedAt(t.Dataset), Next: yourLoad}}
}

func readLane(u *Understanding, p *Picture) DiagramLane {
	lane := DiagramLane{Name: LaneRead}
	if u.Plan != nil {
		line := NotReadYet
		if u.CubeBuilt {
			line = "Built from " + home.CountOf(u.Plan.Rows, u.Family.Noun(u.Plan.Dataset))
		}
		run := &DiagramRun{Auto: true, Trigger: "After each load; an hourly check builds a missing one", Last: u.CubeAt, Next: nextLoad}
		if !u.CubeBuilt {
			run.Next = "Within the hour"
		}
		lane.Cards = append(lane.Cards, DiagramCard{ID: "c:cube", Icon: IconChart, Title: CubeTitle(*u.Plan), Line: Fit(line, MaxLine), Link: "#story",
			EngineerIcon: "athena", EngineerNames: []string{"cube of " + u.Plan.Dataset}, Run: run})
		p.Arrows = append(p.Arrows, DiagramArrow{From: "t:" + u.Plan.Dataset, To: "c:cube"})
	}
	story := DiagramCard{ID: "c:story", Icon: IconSearch, Title: "What the data says", Line: NotReadYet, Link: "#story", EngineerIcon: "athena",
		Run: &DiagramRun{Auto: true, Trigger: "After the summary is built", Last: u.AskedAt, Next: "After the next summary"}}
	if u.Story != nil {
		story.Line = home.CountOf(int64(len(u.Story.Statements)), "statement")
		if u.Asked > 0 {
			story.Line += ", " + home.CountOf(int64(u.Asked), "question") + " asked"
		}
		story.Line = Fit(story.Line, MaxLine)
	}
	lane.Cards = append(lane.Cards, story)
	if u.Plan != nil {
		p.Arrows = append(p.Arrows, DiagramArrow{From: "c:cube", To: "c:story"})
	}
	quality := qualityCard(u.Blocking)
	quality.Run = &DiagramRun{Auto: true, Trigger: "On each load", Last: u.latestLoad(), Next: yourLoad}
	lane.Cards = append(lane.Cards, quality)
	return lane
}

func qualityCard(blocking int) DiagramCard {
	line := "No finding blocks an answer"
	if blocking > 0 {
		line = home.CountOf(int64(blocking), "finding") + " " + map[bool]string{true: "blocks", false: "block"}[blocking == 1] + " an answer"
	}
	return DiagramCard{ID: "c:quality", Icon: IconSearch, Title: "Data quality", Line: line, Link: "quality", EngineerIcon: "glue"}
}

// sourceTitle keeps a source title's head before a comma or a bracket, so a long title still fits a card.
func sourceTitle(title string) string {
	if i := strings.IndexAny(title, ",("); i > 0 && len(title) > MaxTitle {
		title = strings.TrimSpace(title[:i])
	}
	return Fit(title, MaxTitle)
}

func licenseLine(license string) string {
	if strings.HasPrefix(license, "http") {
		return "Under its owner's terms of use"
	}
	return Fit("License: "+license, MaxLine)
}

func sourceCard(e *cube.Enriched) DiagramCard {
	return DiagramCard{ID: "s:" + e.Source.ID, Icon: IconUsers, Title: sourceTitle(e.Source.Title), Line: licenseLine(e.Source.License),
		Dashed: e.Status != cube.EnrichLoaded, Link: "#story", EngineerIcon: "s3tables", EngineerNames: []string{e.Source.ID},
		Run: &DiagramRun{Trigger: "Loaded once, when a person accepts it", Last: e.LoadedAt, Next: "Only when a person loads it again"}}
}

func predictLane(u *Understanding, p *Picture) DiagramLane {
	lane := DiagramLane{Name: LanePredict}
	for i := range u.Family.Labels {
		lane.Cards = append(lane.Cards, labelCard(u, &u.Family.Labels[i]))
	}
	for i := range u.Models {
		m := &u.Models[i]
		c := modelCard(u, m)
		lane.Cards = append(lane.Cards, c)
		if label := labelOf(m.Name); label != "" {
			p.Arrows = append(p.Arrows, DiagramArrow{From: "l:" + label, To: c.ID})
		}
	}
	if len(lane.Cards) == 0 {
		lane.Cards = append(lane.Cards, DiagramCard{ID: "l:none", Icon: IconGear, Title: "No outcome yet", Line: "The data names no outcome to learn", Link: "brain",
			Run: &DiagramRun{Trigger: "When a person names an outcome", Next: "When a person names one"}})
	}
	return lane
}

func labelCard(u *Understanding, l *business.Label) DiagramCard {
	c := DiagramCard{ID: "l:" + l.Dataset + "-" + l.Column, Icon: IconGear, Title: LabelTitle(l.Column), Line: "Found in the data", Link: "brain",
		EngineerIcon: "glue", EngineerNames: []string{l.Dataset + "." + l.Column}, Run: &DiagramRun{Auto: true, Trigger: "On each load", Last: u.loadedAt(l.Dataset), Next: yourLoad}}
	if !u.Accepted["label-"+l.Dataset+"-"+l.Column] {
		c.Badge = BadgeAI
		c.Line = "Proposed, waits for a person"
		c.Run = &DiagramRun{Trigger: "Waits for a person to accept it", Next: "When a person accepts it"}
	}
	return c
}

// labelOf reads the label of a model named label-<dataset>-<column>.
func labelOf(name string) string {
	rest, ok := strings.CutPrefix(name, "label-")
	if !ok {
		return ""
	}
	return rest
}

func modelCard(u *Understanding, m *brain.Model) DiagramCard {
	outcome := m.Name
	if label := labelOf(m.Name); label != "" {
		if _, column, ok := strings.Cut(label, "-"); ok {
			outcome = column
		}
	}
	c := DiagramCard{ID: "m:" + m.Name, Icon: IconGear, Title: ModelTitle(outcome, m.AUC), Line: "Scores each " + u.Family.Noun(u.Family.ID), Link: "brain",
		EngineerIcon: "glue", EngineerNames: []string{m.Name},
		Run: &DiagramRun{Auto: true, Trigger: CronWords(BrainCron) + ", and after each load", Last: m.TrainedAt, Next: u.nextRelearn()}}
	switch m.State {
	case modelChampion:
		c.Badge = BadgeGate
		if m.Decider == deciderRule {
			c.Line = "In use; the rule decides"
		}
	case modelTraining:
		c.Dashed, c.Line = true, "Learning now"
	default:
		c.Dashed, c.Line = true, "Did not meet the bar; not used"
	}
	return c
}

func proposeLane(u *Understanding) DiagramLane {
	c := DiagramCard{ID: "p:count", Icon: IconChat, Title: "No action yet", Line: "In Actions", Link: "actions", Badge: BadgePerson,
		Run: &DiagramRun{Auto: true, Trigger: "After the questions are asked", Last: u.AskedAt, Next: nextLoad}}
	t := u.Tally
	if t.Total() == 0 {
		t = home.Tally{Person: u.Proposals}
	}
	switch {
	case t.Started() > 0:
		c.Title = Fit(t.Counts(), MaxTitle)
	case t.Person == 1:
		c.Title = "1 action waits for a person"
	case t.Person > 1:
		c.Title = Fit(home.CountOf(int64(t.Person), "action")+" wait for a person", MaxTitle)
	}
	if u.TopAction != "" {
		c.Line = Fit(u.TopAction, MaxLine)
	}
	return DiagramLane{Name: LaneProposes, Cards: []DiagramCard{c}}
}
