package writeup

import (
	"encoding/json"
	"fmt"
	"strings"
)

const mediaMetric = "media"

// MediaColumn is one text, image or video column as the embed job's facts.json records it. Code wrote every number;
// a group name is Bedrock's, and only when two samples agreed on the groups.
type MediaColumn struct {
	Column        string       `json:"column"`
	Kind          string       `json:"kind"`
	Values        int64        `json:"values"`
	NearDuplicate float64      `json:"nearDuplicateShare"`
	MaskedShare   float64      `json:"maskedShare"`
	LengthP50     *int         `json:"lengthP50,omitempty"`
	EmptyShare    *float64     `json:"emptyShare,omitempty"`
	Languages     []MediaShare `json:"languages,omitempty"`
	Stable        bool         `json:"stable"`
	Groups        []MediaGroup `json:"groups"`
	Why           string       `json:"why"`
}

type MediaShare struct {
	Language string  `json:"language"`
	Share    float64 `json:"share"`
}

type MediaGroup struct {
	Share float64 `json:"share"`
	Name  *string `json:"name"`
}

// ReadMediaFacts reads an embed run's facts.json.
func ReadMediaFacts(raw []byte) ([]MediaColumn, error) {
	var f struct {
		Columns []MediaColumn `json:"columns"`
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		return nil, fmt.Errorf("read the embed facts: %w", err)
	}
	return f.Columns, nil
}

// MediaFacts are the brief's facts of the text, image and video columns, one sentence each: what a column holds and
// its languages for text, its masked share, and its groups by name when two samples agree on them.
func MediaFacts(cols []MediaColumn) []Fact {
	var out []Fact
	for i := range cols {
		c := &cols[i]
		for j, text := range mediaSentences(c) {
			f := newFact(fmt.Sprintf("media:%s:%d", c.Column, j), mediaMetric, SectionAnalysed, text)
			f.Metric, f.Link = mediaMetric+":"+c.Column, "#columns"
			out = append(out, f)
		}
	}
	return out
}

func mediaSentences(c *MediaColumn) []string {
	first := fmt.Sprintf("The %s column %s holds %d values", c.Kind, c.Column, c.Values)
	if len(c.Languages) > 0 {
		var langs []string
		for _, l := range c.Languages {
			langs = append(langs, fmt.Sprintf("%s %.0f%%", l.Language, 100*l.Share))
		}
		first += " in " + strings.Join(langs, ", ")
	}
	if c.LengthP50 != nil {
		first += fmt.Sprintf(", typically %d characters long", *c.LengthP50)
	}
	out := []string{first + "."}
	if c.MaskedShare > 0 {
		out = append(out, fmt.Sprintf("In %s, %.1f%% of values held a personal value, masked before embedding.", c.Column, 100*c.MaskedShare))
	}
	if !c.Stable || len(c.Groups) == 0 {
		return append(out, fmt.Sprintf("The values of %s form no stable groups, since %s.", c.Column, c.Why))
	}
	var named []string
	for _, g := range c.Groups {
		if g.Name != nil && *g.Name != "" {
			named = append(named, fmt.Sprintf("%s %.0f%%", *g.Name, 100*g.Share))
		}
	}
	groups := fmt.Sprintf("The values of %s fall into %d stable groups", c.Column, len(c.Groups))
	if len(named) > 0 {
		groups += ": " + strings.Join(named, ", ")
	}
	return append(out, groups+".")
}
