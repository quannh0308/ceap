package modelrecipe

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/plain"
	"log/slog"
	"math"
	"path"
	"slices"
	"sort"
	"strings"
)

//go:embed contracts/*.json
var contractFiles embed.FS

type SideInput struct {
	Name     string `json:"name"`
	Contract string `json:"contract"`
	From     string `json:"from"`
	When     string `json:"when,omitempty"`
}

type Contract struct {
	Contract   string      `json:"contract"`
	Block      string      `json:"block"`
	Flow       string      `json:"flow"`
	MainInput  string      `json:"mainInput"`
	SideInputs []SideInput `json:"sideInputs"`
	Data       JSONSchema  `json:"data"`
}

type JSONSchema struct {
	Type                 any                   `json:"type,omitempty"`
	Required             []string              `json:"required,omitempty"`
	Properties           map[string]JSONSchema `json:"properties,omitempty"`
	AdditionalProperties any                   `json:"additionalProperties,omitempty"`
	Items                *JSONSchema           `json:"items,omitempty"`
	Enum                 []any                 `json:"enum,omitempty"`
	Minimum              *float64              `json:"minimum,omitempty"`
}

const (
	FromLive     = "live"
	FromCarry    = "carry"
	FromStore    = "store"
	FromTable    = "table"
	FromSecret   = "secret"
	FromApproval = "approval"
	FromRecipe   = "recipe"
	FlowContract = "flow/1"
)

var (
	contracts       map[string]Contract
	envelope        JSONSchema
	ErrChain        = errors.New("the chain does not fit")
	ErrOutputSchema = errors.New("the block output does not match its contract")
)

func init() {
	entries, err := contractFiles.ReadDir("contracts")
	if err != nil {
		panic(err)
	}
	contracts = map[string]Contract{}
	for _, e := range entries {
		raw, err := contractFiles.ReadFile(path.Join("contracts", e.Name()))
		if err != nil {
			panic(err)
		}
		if e.Name() == "envelope.json" {
			mustDecode(raw, &envelope)
			continue
		}
		var c Contract
		mustDecode(raw, &c)
		contracts[c.Block] = c
	}
}

func mustDecode(raw []byte, v any) {
	if err := json.Unmarshal(raw, v); err != nil {
		panic(fmt.Sprintf("read a block contract: %v", err))
	}
}

func ContractOf(block string) (Contract, bool) {
	c, ok := contracts[block]
	return c, ok
}

func ContractFiles() embed.FS { return contractFiles }

func (c Contract) Side(name string) (SideInput, bool) {
	for _, s := range c.SideInputs {
		if s.Name == name {
			return s, true
		}
	}
	return SideInput{}, false
}

func ValidateOutput(block string, raw []byte) error {
	c, ok := contracts[block]
	if !ok {
		return fmt.Errorf("%w: no contract for block %s", ErrOutputSchema, block)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return fmt.Errorf("%w: %w", ErrOutputSchema, err)
	}
	var problems []string
	validate(envelope, doc, "$", &problems)
	if doc["contract"] != c.Contract || doc["block"] != block {
		problems = append(problems, fmt.Sprintf("$.contract: must be %s for block %s", c.Contract, block))
	}
	if doc["state"] == "passed" || doc["state"] == "carried" {
		validate(c.Data, doc["data"], "$.data", &problems)
	}
	if len(problems) > 0 {
		sort.Strings(problems)
		return fmt.Errorf("%w: %s", ErrOutputSchema, strings.Join(problems, "; "))
	}
	return nil
}

func validate(s JSONSchema, v any, at string, problems *[]string) {
	if !typeFits(s.Type, v) {
		*problems = append(*problems, fmt.Sprintf("%s: must be %v", at, s.Type))
		return
	}
	if len(s.Enum) > 0 && !slices.Contains(s.Enum, v) {
		*problems = append(*problems, fmt.Sprintf("%s: must be one of %v", at, s.Enum))
	}
	if n, ok := v.(float64); ok && s.Minimum != nil && n < *s.Minimum {
		*problems = append(*problems, fmt.Sprintf("%s: must be at least %v", at, *s.Minimum))
	}
	switch x := v.(type) {
	case map[string]any:
		validateObject(s, x, at, problems)
	case []any:
		if s.Items != nil {
			for i, it := range x {
				validate(*s.Items, it, fmt.Sprintf("%s[%d]", at, i), problems)
			}
		}
	}
}

func validateObject(s JSONSchema, x map[string]any, at string, problems *[]string) {
	for _, r := range s.Required {
		if _, ok := x[r]; !ok {
			*problems = append(*problems, fmt.Sprintf("%s.%s: is required", at, r))
		}
	}
	for k, val := range x {
		if p, ok := s.Properties[k]; ok {
			validate(p, val, at+"."+k, problems)
			continue
		}
		switch extra := s.AdditionalProperties.(type) {
		case bool:
			if !extra {
				*problems = append(*problems, fmt.Sprintf("%s.%s: is not allowed", at, k))
			}
		case map[string]any:
			var sub JSONSchema
			raw, _ := json.Marshal(extra)
			_ = json.Unmarshal(raw, &sub)
			validate(sub, val, at+"."+k, problems)
		}
	}
}

func typeFits(t, v any) bool {
	switch tt := t.(type) {
	case nil:
		return true
	case string:
		return oneTypeFits(tt, v)
	case []any:
		for _, one := range tt {
			if s, ok := one.(string); ok && oneTypeFits(s, v) {
				return true
			}
		}
	}
	return false
}

func oneTypeFits(t string, v any) bool {
	switch t {
	case "string":
		_, ok := v.(string)
		return ok
	case "integer":
		n, ok := v.(float64)
		return ok && n == math.Trunc(n)
	case "number":
		_, ok := v.(float64)
		return ok
	case "boolean":
		_, ok := v.(bool)
		return ok
	case "object":
		_, ok := v.(map[string]any)
		return ok
	case "array":
		_, ok := v.([]any)
		return ok
	case "null":
		return v == nil
	}
	return false
}

type BlockContracts func(block string, version int) (string, error)

func ChainCheck(r Recipe, flow string, blocks []string, contractOf BlockContracts, resolvable func(SideInput) bool) []Problem {
	var problems []Problem
	prev := FlowContract
	if flow == FlowExperiment {
		prev = "proposal/1"
	}
	for i, name := range blocks {
		c, ok := contracts[name]
		if !ok {
			problems = append(problems, Problem{Field: "blocks." + name, Reason: "has no contract"})
			continue
		}
		if i > 0 && c.MainInput != prev || i == 0 && c.MainInput != prev && c.MainInput != FlowContract {
			problems = append(problems, Problem{Field: "blocks." + name, Reason: fmt.Sprintf("reads %s, and the block before writes %s", c.MainInput, prev)})
		}
		problems = append(problems, swappedFits(r, name, c, contractOf)...)
		for _, s := range c.SideInputs {
			if SideApplies(r, s) && !resolvable(s) {
				problems = append(problems, Problem{Field: "blocks." + name, Reason: fmt.Sprintf("side input %s (%s) cannot be found for this recipe", s.Name, s.Contract)})
			}
		}
		prev = c.Contract
	}
	return problems
}

func swappedFits(r Recipe, name string, c Contract, contractOf BlockContracts) []Problem {
	b, ok := r.Blocks[name]
	if !ok || b.Source == SourceDefault || contractOf == nil {
		return nil
	}
	got, err := contractOf(name, b.Version)
	switch {
	case err != nil && !errors.Is(err, ErrNotFound):
		slog.Error("a recipe check could not read a block version", "block", name, "version", b.Version, "error", err.Error())
		return []Problem{{Field: "blocks." + name, Reason: fmt.Sprintf("version %d of the %s block cannot be read: %s", b.Version, name, plain.CauseWords(err.Error()))}}
	case err != nil:
		return []Problem{{Field: "blocks." + name, Reason: fmt.Sprintf("version %d of the %s block was never saved as its own block version, so a run cannot check it fits; save the block again to store it", b.Version, name)}}
	case got != c.Contract:
		return []Problem{{Field: "blocks." + name, Reason: fmt.Sprintf("version %d writes %s, and the chain needs %s", b.Version, got, c.Contract)}}
	}
	return nil
}

func SideApplies(r Recipe, s SideInput) bool {
	switch s.When {
	case "":
		return true
	case SelectPeak:
		sel, _ := Settings[SelectSettings](r.Block(BlockSelect))
		return sel.Rule == SelectPeak
	case UnitZoneHour:
		return r.Unit.Kind == UnitZoneHour
	case ArmsSalted, ArmsPairs:
		return r.Arms.Kind == s.When
	}
	return false
}

func FlowBlocks(flow, mode string) []string {
	blocks := slices.Clone(Flows[flow])
	if mode == ModeTrial && flow == FlowTrain {
		return slices.DeleteFunc(blocks, func(b string) bool { return b == BlockAccept })
	}
	return blocks
}
