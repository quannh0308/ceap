package packs

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v4"
)

var readKinds = []string{"text", "amount", "time", "category", "person", "item", "score", "status", "flag", "key", "other", "entity"}

// Kinds are the kinds a pack role may name: the ones every reader knows, then the telco kinds only packs know.
var Kinds = append(slices.Clone(readKinds), "duration", "count")

// ReadKind is the kind the role tags carry: a kind the readers do not know reads as other.
func ReadKind(kind string) string {
	if slices.Contains(readKinds, kind) {
		return kind
	}
	return "other"
}

// Defaults are the packs every family reads; a domain or shop pack comes from a confirmed choice or the suggestion.
var Defaults = []string{"general@1.0.0"}

var ErrInvalid = errors.New("invalid pack")

type Values struct {
	Type string   `yaml:"type"`
	Set  []string `yaml:"set"`
}

type Role struct {
	Name     string   `yaml:"name"`
	Kind     string   `yaml:"kind"`
	Describe string   `yaml:"describe"`
	Names    []string `yaml:"names"`
	Values   Values   `yaml:"values"`
	Personal string   `yaml:"personal"`
	patterns []*regexp.Regexp
}

type TableRole struct {
	Name  string   `yaml:"name"`
	Noun  string   `yaml:"noun"`
	Needs []string `yaml:"needs"`
}

type Learn struct {
	Via       string `yaml:"via"`
	App       string `yaml:"app"`
	Milestone string `yaml:"milestone"`
}

type Outcome struct {
	Name      string   `yaml:"name"`
	Entity    string   `yaml:"entity"`
	Label     string   `yaml:"label"`
	Needs     []string `yaml:"needs"`
	Dated     string   `yaml:"dated"`
	LabelTime string   `yaml:"labelTime"`
	Learn     Learn    `yaml:"learn"`
	Refused   string   `yaml:"refused"`
	Rule      string   `yaml:"rule"`
}

type Pack struct {
	Name         string                       `yaml:"pack"`
	Version      string                       `yaml:"version"`
	Summary      string                       `yaml:"summary"`
	Family       string                       `yaml:"family"`
	Roles        []Role                       `yaml:"roles"`
	Tables       []TableRole                  `yaml:"tables"`
	Words        map[string]map[string]string `yaml:"words"`
	Nouns        map[string]string            `yaml:"nouns"`
	Signals      []string                     `yaml:"signals"`
	OutcomeFiles []string                     `yaml:"outcomes"`
	Outcomes     []Outcome                    `yaml:"-"`
}

func (p Pack) ID() string { return p.Name + "@" + p.Version }

func (p Pack) Domain() bool { return p.Name != "general" && p.Name != "shop" }

func (p Pack) Role(name string) (Role, bool) {
	i := slices.IndexFunc(p.Roles, func(r Role) bool { return r.Name == name })
	if i < 0 {
		return Role{}, false
	}
	return p.Roles[i], true
}

func (r Role) Matches(plainName string) bool {
	return slices.ContainsFunc(r.patterns, func(re *regexp.Regexp) bool { return re.MatchString(plainName) })
}

func Load(files fs.FS) (map[string]Pack, error) {
	dirs, err := fs.ReadDir(files, ".")
	if err != nil {
		return nil, fmt.Errorf("load packs: %w", err)
	}
	out := map[string]Pack{}
	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}
		p, err := loadPack(files, d.Name())
		if err != nil {
			return nil, err
		}
		out[p.ID()] = p
	}
	return out, nil
}

func loadPack(files fs.FS, dir string) (Pack, error) {
	var p Pack
	if err := readYAML(files, path.Join(dir, "pack.yaml"), &p); err != nil {
		return Pack{}, err
	}
	for _, name := range p.OutcomeFiles {
		var o Outcome
		if err := readYAML(files, path.Join(dir, name), &o); err != nil {
			return Pack{}, err
		}
		p.Outcomes = append(p.Outcomes, o)
	}
	if err := Validate(&p); err != nil {
		return Pack{}, err
	}
	return p, nil
}

func readYAML(files fs.FS, name string, into any) error {
	raw, err := fs.ReadFile(files, name)
	if err != nil {
		return fmt.Errorf("read %s: %w", name, err)
	}
	if err := yaml.Unmarshal(raw, into); err != nil {
		return fmt.Errorf("parse %s: %w: %w", name, ErrInvalid, err)
	}
	return nil
}

func Validate(p *Pack) error {
	seen := map[string]bool{}
	for i := range p.Roles {
		r := &p.Roles[i]
		if err := compileRole(r); err != nil {
			return fmt.Errorf("%s role %s: %w", p.ID(), r.Name, err)
		}
		if seen[r.Name] {
			return fmt.Errorf("%s: duplicate pack role %s: %w", p.ID(), r.Name, ErrInvalid)
		}
		seen[r.Name] = true
	}
	for i := range p.Outcomes {
		if err := checkNeeds(p, &p.Outcomes[i]); err != nil {
			return err
		}
	}
	return nil
}

func compileRole(r *Role) error {
	if !slices.Contains(Kinds, r.Kind) {
		return fmt.Errorf("unknown kind %q: %w", r.Kind, ErrInvalid)
	}
	r.patterns = nil
	for _, n := range r.Names {
		re, err := regexp.Compile(n)
		if err != nil {
			return fmt.Errorf("name rule %q: %w: %w", n, ErrInvalid, err)
		}
		r.patterns = append(r.patterns, re)
	}
	return nil
}

func checkNeeds(p *Pack, o *Outcome) error {
	if _, ok := p.Role(o.Dated); o.Dated != "" && !ok {
		return fmt.Errorf("%s outcome %s is dated by %s, which the pack does not define: %w", p.ID(), o.Name, o.Dated, ErrInvalid)
	}
	for _, need := range o.Needs {
		table, role, _ := strings.Cut(need, ".")
		_, hasRole := p.Role(role)
		hasTable := slices.ContainsFunc(p.Tables, func(t TableRole) bool { return t.Name == table })
		if !hasRole || !hasTable {
			return fmt.Errorf("%s outcome %s needs %s, which the pack does not define: %w", p.ID(), o.Name, need, ErrInvalid)
		}
	}
	return nil
}

func Resolve(all map[string]Pack, ids []string) ([]Pack, error) {
	if len(ids) == 0 {
		ids = Defaults
	}
	out := make([]Pack, 0, len(ids))
	for _, id := range ids {
		p, ok := all[id]
		if !ok {
			return nil, fmt.Errorf("unknown pack %s: %w", id, ErrInvalid)
		}
		out = append(out, p)
	}
	return out, nil
}

// Noun names one row of a table with these columns: the table role that needs the most roles and finds all of them.
func (p *Pack) Noun(columns []string) string {
	best, most := "", 0
	for _, t := range p.Tables {
		if len(t.Needs) > most && !slices.ContainsFunc(t.Needs, func(need string) bool { return !p.matchesAny(need, columns) }) {
			best, most = t.Noun, len(t.Needs)
		}
	}
	return best
}

func (p *Pack) matchesAny(role string, columns []string) bool {
	r, ok := p.Role(role)
	return ok && slices.ContainsFunc(columns, func(c string) bool { return r.Matches(Plain(c)) })
}
