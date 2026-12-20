// Package playbook holds what businesses of each domain often do, one reviewed YAML file per domain. Each practice
// names its public sources with the line quoted from them, the lever it pulls, the action it becomes and the checks
// that test it on a family's data. A model never adds a practice; a change is a reviewed change to a file here.
package playbook

import (
	"bytes"
	"embed"
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"sync"

	"go.yaml.in/yaml/v4"

	"github.com/quannh0308/ceap/services/internal/understand/askceap"
)

//go:embed *.yaml
var files embed.FS

const (
	Other     = "other"
	ReadDate  = "2006-01-02"
	FileGlob  = "*.yaml"
	MaxChecks = 3
)

// Domain is one kind of data in the world, with the signals its cube plan must show, who sets its prices by place,
// and its practices.
type Domain struct {
	ID           string        `yaml:"domain"`
	Title        string        `yaml:"title"`
	Describe     string        `yaml:"describe"`
	Signals      Signals       `yaml:"signals"`
	PriceSetters []PriceSetter `yaml:"price_setters"`
	Practices    []Practice    `yaml:"practices"`
	// Terms are plain names for raw column words the domain's data uses, which the brief writes in their place.
	Terms map[string]string `yaml:"terms,omitempty"`
}

// Signals are the cube shape and the plan fields that must be set for data to be read as the domain.
type Signals struct {
	Shape  string   `yaml:"shape"`
	Fields []string `yaml:"fields"`
}

// PriceSetter is who sets the price in a place, with the source that says so.
type PriceSetter struct {
	Place  string `yaml:"place"`
	Who    string `yaml:"who"`
	Name   string `yaml:"name"`
	Source Source `yaml:"source"`
}

// Source is one public page, the day it was read and the line quoted from it.
type Source struct {
	URL   string `yaml:"url"`
	Read  string `yaml:"read"`
	Quote string `yaml:"quote"`
}

// Practice is one thing businesses of the domain often do.
type Practice struct {
	ID      string   `yaml:"id"`
	Title   string   `yaml:"title"`
	Says    string   `yaml:"says"`
	Lever   string   `yaml:"lever"`
	Action  string   `yaml:"action"`
	Mode    string   `yaml:"mode,omitempty"`
	Sources []Source `yaml:"sources"`
	Checks  []Check  `yaml:"checks"`
}

// Check tests a practice on the data: a spec 47 plan on the cube or a stored spec 46b answer, read by a named rule.
type Check struct {
	ID       string        `yaml:"id"`
	Plan     *askceap.Plan `yaml:"plan,omitempty"`
	Question string        `yaml:"question,omitempty"`
	Rule     string        `yaml:"rule"`
}

// Matches says whether a stored question id is the one the check reads; a trailing * matches any suffix.
func (c Check) Matches(id string) bool {
	if prefix, ok := strings.CutSuffix(c.Question, "*"); ok {
		return prefix != "" && strings.HasPrefix(id, prefix)
	}
	return c.Question != "" && id == c.Question
}

var (
	loaded  []Domain
	loadErr error
	once    sync.Once
)

// Domains are the playbook's domains in id order.
func Domains() ([]Domain, error) {
	once.Do(func() { loaded, loadErr = readAll(files) })
	return slices.Clone(loaded), loadErr
}

// Find is one domain by id.
func Find(id string) (Domain, bool) {
	all, err := Domains()
	if err != nil {
		return Domain{}, false
	}
	i := slices.IndexFunc(all, func(d Domain) bool { return d.ID == id })
	if i < 0 {
		return Domain{}, false
	}
	return all[i], true
}

// IDs are the domain ids of the closed list a model picks from.
func IDs() []string {
	all, _ := Domains()
	out := make([]string, 0, len(all))
	for i := range all {
		out = append(out, all[i].ID)
	}
	return out
}

func readAll(fsys fs.FS) ([]Domain, error) {
	names, err := fs.Glob(fsys, FileGlob)
	if err != nil {
		return nil, err
	}
	slices.Sort(names)
	out := make([]Domain, 0, len(names))
	for _, n := range names {
		d, err := readFile(fsys, n)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, nil
}

func readFile(fsys fs.FS, name string) (Domain, error) {
	raw, err := fs.ReadFile(fsys, name)
	if err != nil {
		return Domain{}, err
	}
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	var d Domain
	if err := dec.Decode(&d); err != nil {
		return Domain{}, fmt.Errorf("read playbook %s: %w", name, err)
	}
	if d.ID+".yaml" != name {
		return Domain{}, fmt.Errorf("playbook %s holds domain %q", name, d.ID)
	}
	return d, nil
}

// PriceSetterFor is who sets the price in a place, and false when the playbook names nobody there.
func (d Domain) PriceSetterFor(place string) (PriceSetter, bool) {
	i := slices.IndexFunc(d.PriceSetters, func(p PriceSetter) bool { return place != "" && strings.EqualFold(p.Place, place) })
	if i < 0 {
		return PriceSetter{}, false
	}
	return d.PriceSetters[i], true
}

// AllSources are every source of the domain: its price setters' and its practices'.
func (d Domain) AllSources() []Source {
	var out []Source
	for _, p := range d.PriceSetters {
		out = append(out, p.Source)
	}
	for i := range d.Practices {
		out = append(out, d.Practices[i].Sources...)
	}
	return out
}
