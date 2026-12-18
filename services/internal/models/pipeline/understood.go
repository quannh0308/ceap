package pipeline

import (
	"fmt"
	"strings"

	"github.com/quannh0308/ceap/services/internal/models/brain"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

const (
	LaneData     = "Your data"
	LaneRead     = "What CEAP read"
	LanePredict  = "What CEAP can predict"
	LaneProposes = "What CEAP proposes"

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
	Accepted  map[string]bool
	Proposals int
}

// DiagramCard is one card of a picture: an icon, a title, one plain line, a badge and the page it links to.
type DiagramCard struct {
	ID, Icon, Title, Line, Badge, Link string
	Dashed                             bool
	EngineerIcon                       string
	EngineerNames                      []string
}

// DiagramLane is a labelled row of cards.
type DiagramLane struct {
	Name  string
	Cards []DiagramCard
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

// DrawUnderstanding lays out the four lanes. Cards only link: no state chip, action title, button, metric or story text.
func DrawUnderstanding(u *Understanding, joined string) Picture {
	var p Picture
	data := DiagramLane{Name: LaneData}
	n := home.FamilyNumbers(u.Family)
	for i, t := range n.Tables {
		data.Cards = append(data.Cards, tableCard(u, t, joined, i))
	}
	for _, l := range u.Family.Group.Links {
		if !u.Hidden[l.From] && !u.Hidden[l.To] {
			p.Arrows = append(p.Arrows, DiagramArrow{From: "t:" + l.From, To: "t:" + l.To, Label: JoinWords(l.Column)})
		}
	}
	read := readLane(u, &p)
	p.Lanes = append(p.Lanes, data, read, predictLane(u, &p), proposeLane(u))
	return p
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
		EngineerIcon: "s3tables", EngineerNames: []string{t.Dataset}}
}

func readLane(u *Understanding, p *Picture) DiagramLane {
	lane := DiagramLane{Name: LaneRead}
	if u.Plan != nil {
		line := NotReadYet
		if u.CubeBuilt {
			line = "Built from " + home.CountOf(u.Plan.Rows, u.Family.Noun(u.Plan.Dataset))
		}
		lane.Cards = append(lane.Cards, DiagramCard{ID: "c:cube", Icon: IconChart, Title: CubeTitle(*u.Plan), Line: Fit(line, MaxLine), Link: "#story",
			EngineerIcon: "athena", EngineerNames: []string{"cube of " + u.Plan.Dataset}})
		p.Arrows = append(p.Arrows, DiagramArrow{From: "t:" + u.Plan.Dataset, To: "c:cube"})
	}
	story := DiagramCard{ID: "c:story", Icon: IconSearch, Title: "What the data says", Line: NotReadYet, Link: "#story", EngineerIcon: "athena"}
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
	lane.Cards = append(lane.Cards, qualityCard(u.Blocking))
	for i := range u.Sources {
		lane.Cards = append(lane.Cards, sourceCard(&u.Sources[i]))
	}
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
		Dashed: e.Status != cube.EnrichLoaded, Link: "#story", EngineerIcon: "s3tables", EngineerNames: []string{e.Source.ID}}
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
		lane.Cards = append(lane.Cards, DiagramCard{ID: "l:none", Icon: IconGear, Title: "No outcome yet", Line: NotReadYet, Link: "brain"})
	}
	return lane
}

func labelCard(u *Understanding, l *business.Label) DiagramCard {
	c := DiagramCard{ID: "l:" + l.Dataset + "-" + l.Column, Icon: IconGear, Title: LabelTitle(l.Column), Line: "Found in the data", Link: "brain",
		EngineerIcon: "glue", EngineerNames: []string{l.Dataset + "." + l.Column}}
	if !u.Accepted["label-"+l.Dataset+"-"+l.Column] {
		c.Badge = BadgeAI
		c.Line = "Proposed, waits for a person"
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
		Badge: BadgeGate, EngineerIcon: "glue", EngineerNames: []string{m.Name}}
	if m.Decider == deciderRule {
		c.Line = "rule decides"
	}
	if !u.Accepted[m.Name] {
		c.Dashed, c.Line = true, Fit(c.Line+", proposed", MaxLine)
	}
	return c
}

func proposeLane(u *Understanding) DiagramLane {
	title := home.CountOf(int64(u.Proposals), "action")
	if u.Proposals == 0 {
		title = "No action yet"
	}
	return DiagramLane{Name: LaneProposes, Cards: []DiagramCard{{ID: "p:count", Icon: IconChat, Title: title, Line: "In Actions", Link: "actions", Badge: BadgePerson,
		EngineerIcon: "lambda", EngineerNames: []string{fmt.Sprintf("%d suggested actions", u.Proposals)}}}}
}
