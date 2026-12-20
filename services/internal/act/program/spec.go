package program

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"regexp"

	"go.yaml.in/yaml/v4"
)

const (
	MaxSpecBytes           = 64 << 10
	MaxGapsSQLBytes        = 32 << 10
	DefaultChoose          = "best_value_minus_cost"
	DefaultPriority        = 50
	DefaultMinGainAtBudget = 0.02
	specPath               = "spec"
	gapsPath               = "gaps"
)

type Spec struct {
	Program string `yaml:"program"`
	// Title names the program in words, as the action a person accepted names it; the id stays a slug.
	Title       string            `yaml:"title,omitempty"`
	Dataset     string            `yaml:"dataset"`
	Joins       map[string]string `yaml:"joins,omitempty"`
	Gaps        string            `yaml:"gaps"`
	Subject     string            `yaml:"subject"`
	Eligibility Eligibility       `yaml:"eligibility"`
	Actions     []Action          `yaml:"actions"`
	Choose      string            `yaml:"choose"`
	Arbitration Arbitration       `yaml:"arbitration"`
	Holdout     float64           `yaml:"holdout"`
	Success     string            `yaml:"success"`
	Rank        *Rank             `yaml:"rank,omitempty"`
	Schedule    string            `yaml:"schedule,omitempty"`
	Approve     string            `yaml:"approve,omitempty"`
	Receipts    *Receipts         `yaml:"receipts,omitempty"`
	Outcome     *Outcome          `yaml:"outcome,omitempty"`
}

type Outcome struct {
	SQL        string `yaml:"sql"`
	WindowDays int    `yaml:"window_days"`
}

type Receipts struct {
	WindowDays int `yaml:"window_days"`
}

type Eligibility struct {
	Exclude      []string `yaml:"exclude"`
	CooldownDays int      `yaml:"cooldown_days"`
}

type Action struct {
	Kind             string            `yaml:"kind"`
	Method           string            `yaml:"method,omitempty"`
	MinConfidence    *float64          `yaml:"min_confidence,omitempty"`
	Who              string            `yaml:"who,omitempty"`
	Channel          string            `yaml:"channel,omitempty"`
	Cost             *float64          `yaml:"cost,omitempty"`
	ExpectedResponse *float64          `yaml:"expected_response,omitempty"`
	MinScore         *float64          `yaml:"min_score,omitempty"`
	MaxHoldHours     *int              `yaml:"max_hold_hours,omitempty"`
	OnTimeout        string            `yaml:"on_timeout,omitempty"`
	OnError          string            `yaml:"on_error,omitempty"`
	Job              string            `yaml:"job,omitempty"`
	MaxAttempts      *int              `yaml:"max_attempts,omitempty"`
	Arguments        map[string]string `yaml:"arguments,omitempty"`
	Mode             string            `yaml:"mode,omitempty"`
	Server           string            `yaml:"server,omitempty"`
	Tool             string            `yaml:"tool,omitempty"`
	TopK             *int              `yaml:"top_k,omitempty"`
	To               string            `yaml:"to,omitempty"`
	Format           string            `yaml:"format,omitempty"`
	Include          []string          `yaml:"include,omitempty"`
	Suggested        string            `yaml:"suggested,omitempty"`
}

type Arbitration struct {
	Priority int                `yaml:"priority"`
	Budget   map[string]float64 `yaml:"budget"`
}

type Rank struct {
	Model           string  `yaml:"model"`
	Label           string  `yaml:"label,omitempty"`
	Features        string  `yaml:"features,omitempty"`
	MinGainAtBudget float64 `yaml:"min_gain_at_budget,omitempty"`
	BudgetPerDay    int     `yaml:"budget_per_day,omitempty"`
	Serving         string  `yaml:"serving,omitempty"`
}

const (
	ServingBatch  = "batch"
	ServingOnline = "online"
)

func (r Rank) Online() bool { return r.Serving == ServingOnline }

func (r Rank) EffectiveMinGainAtBudget() float64 {
	if r.MinGainAtBudget == 0 {
		return DefaultMinGainAtBudget
	}
	return r.MinGainAtBudget
}

type Problem struct {
	Path    string
	Message string
}

type Warning struct {
	Path    string
	Message string
}

type Bundle struct {
	Spec     Spec
	SpecYAML string
	GapsSQL  string
}

func buildDefaultSpec() Spec {
	return Spec{Choose: DefaultChoose, Arbitration: Arbitration{Priority: DefaultPriority}}
}

func ParseBundle(specYAML, gapsSQL []byte) (Bundle, []Problem) {
	var problems []Problem
	if len(specYAML) > MaxSpecBytes {
		problems = append(problems, Problem{Path: specPath, Message: "is larger than 64 KB"})
	}
	if len(gapsSQL) > MaxGapsSQLBytes {
		problems = append(problems, Problem{Path: gapsPath, Message: "is larger than 32 KB"})
	}
	if len(problems) > 0 {
		return Bundle{}, problems
	}
	spec, problems := parseSpec(specYAML)
	return Bundle{Spec: spec, SpecYAML: string(specYAML), GapsSQL: string(gapsSQL)}, problems
}

var oldMinGainKey = regexp.MustCompile(`(?m)^(\s+)min_lift:`)

func parseSpec(data []byte) (Spec, []Problem) {
	spec := buildDefaultSpec()
	data = oldMinGainKey.ReplaceAll(data, []byte("${1}min_gain_at_budget:"))
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	err := dec.Decode(&spec)
	var many *yaml.LoadErrors
	var one *yaml.LoadError
	switch {
	case errors.Is(err, io.EOF):
		return spec, []Problem{{Path: specPath, Message: "is empty"}}
	case errors.As(err, &many):
		return spec, locateProblems(data, many.Errors)
	case errors.As(err, &one):
		return spec, []Problem{{Path: specPath, Message: formatLoadError(one)}}
	case err != nil:
		return spec, []Problem{{Path: specPath, Message: err.Error()}}
	}
	if err := dec.Decode(new(yaml.Node)); !errors.Is(err, io.EOF) {
		return spec, []Problem{{Path: specPath, Message: "must hold exactly one YAML document"}}
	}
	return spec, nil
}

func locateProblems(data []byte, errs []*yaml.LoadError) []Problem {
	var root yaml.Node
	paths := map[[2]int]string{}
	if yaml.Unmarshal(data, &root) == nil {
		indexPaths(&root, "", paths)
	}
	problems := make([]Problem, len(errs))
	for i, e := range errs {
		path := paths[[2]int{e.Mark.Line, e.Mark.Column}]
		if path == "" {
			path = specPath
		}
		problems[i] = Problem{Path: path, Message: formatLoadError(e)}
	}
	return problems
}

func indexPaths(n *yaml.Node, path string, out map[[2]int]string) {
	out[[2]int{n.Line, n.Column}] = path
	switch n.Kind {
	case yaml.DocumentNode:
		for _, c := range n.Content {
			indexPaths(c, path, out)
		}
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			key := joinPath(path, n.Content[i].Value)
			indexPaths(n.Content[i+1], key, out)
			out[[2]int{n.Content[i].Line, n.Content[i].Column}] = key
		}
	case yaml.SequenceNode:
		for i, c := range n.Content {
			indexPaths(c, fmt.Sprintf("%s[%d]", path, i), out)
		}
	}
}

func joinPath(parent, key string) string {
	if parent == "" {
		return key
	}
	return parent + "." + key
}

func formatLoadError(e *yaml.LoadError) string {
	message := e.Message
	var field, kind string
	if _, err := fmt.Sscanf(message, "field %s not found in type %s", &field, &kind); err == nil {
		message = "is not a known key"
	}
	return fmt.Sprintf("%s (line %d, column %d)", message, e.Mark.Line, e.Mark.Column)
}

func MarshalSpec(s Spec) ([]byte, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(s); err != nil {
		return nil, fmt.Errorf("marshal spec %s: %w", s.Program, err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("marshal spec %s: %w", s.Program, err)
	}
	return buf.Bytes(), nil
}
