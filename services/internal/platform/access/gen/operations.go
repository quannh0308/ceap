package main

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"go.yaml.in/yaml/v4"
)

var (
	methods     = []string{"get", "post", "put", "patch", "delete"}
	rights      = []string{"read", "analyse", "build", "approve", "administer", "approve_run", "use", "none"}
	whole       = []string{"self", "signed_in", "list", "org", "public"}
	objectKinds = []string{"dataset", "program", "model", "memo", "report", "source", "family", "run", "pin", "connector-run", "unit", "any"}
	ownedKinds  = []string{"dataset", "program", "model", "memo", "report", "source"}
	openOps     = []string{"getAnswerPage", "postResults"}
)

// Ref is one object of an operation, as the generated code builds it.
type Ref struct {
	Kind     string
	KindExpr string
	Right    string
	Expr     string
	Field    string
	Form     string
	Unit     string
}

// Operation is one declared operation of the spec.
type Operation struct {
	ID     string
	GoName string
	Right  string
	Object string
	Also   string
	Public bool
	Refs   []Ref
	Owns   string
}

type document struct {
	Paths      map[string]map[string]any `yaml:"paths"`
	Components map[string]map[string]any `yaml:"components"`
}

// LoadOperations reads every operation and its x-ceap-right, x-ceap-object and x-ceap-also declarations.
func LoadOperations(spec []byte) ([]Operation, error) {
	var doc document
	if err := yaml.Unmarshal(spec, &doc); err != nil {
		return nil, fmt.Errorf("parse spec: %w", err)
	}
	var ops []Operation
	var problems []error
	for path, item := range doc.Paths {
		for _, method := range methods {
			raw, ok := item[method].(map[string]any)
			if !ok {
				continue
			}
			op, err := buildOperation(&doc, raw, readParams(&doc, item, raw))
			if err != nil {
				problems = append(problems, fmt.Errorf("%s %s: %w", strings.ToUpper(method), path, err))
				continue
			}
			ops = append(ops, op)
		}
	}
	sort.Slice(ops, func(i, j int) bool { return ops[i].GoName < ops[j].GoName })
	return ops, errors.Join(problems...)
}

func buildOperation(doc *document, raw map[string]any, params []string) (Operation, error) {
	id, _ := raw["operationId"].(string)
	op := Operation{ID: id, GoName: exportName(id)}
	op.Right, _ = raw["x-ceap-right"].(string)
	op.Object, _ = raw["x-ceap-object"].(string)
	op.Also, _ = raw["x-ceap-also"].(string)
	security, hasSecurity := raw["security"].([]any)
	op.Public = hasSecurity && len(security) == 0
	switch {
	case id == "":
		return op, errors.New("no operationId")
	case op.Right == "" || op.Object == "":
		return op, fmt.Errorf("%s has no x-ceap-right or x-ceap-object", id)
	case !slices.Contains(rights, op.Right):
		return op, fmt.Errorf("%s: unknown right %q", id, op.Right)
	}
	if err := checkPublic(&op); err != nil {
		return op, err
	}
	body := resolveSchema(doc, readBody(raw["requestBody"]))
	main, err := buildRef(doc, &op, op.Object, op.Right, params, body)
	if err != nil {
		return op, fmt.Errorf("%s: %w", id, err)
	}
	op.Refs = append(op.Refs, main...)
	if op.Also != "" {
		kind, rest, _ := strings.Cut(op.Also, ":")
		source, right, ok := cutLast(rest)
		if !ok || !slices.Contains(rights, right) {
			return op, fmt.Errorf("%s: x-ceap-also %q must be <kind>:<source>:<right>", id, op.Also)
		}
		also, err := buildRef(doc, &op, kind+":"+source, right, params, body)
		if err != nil {
			return op, fmt.Errorf("%s: x-ceap-also: %w", id, err)
		}
		op.Refs = append(op.Refs, also...)
	}
	return op, nil
}

func checkPublic(op *Operation) error {
	public := op.Object == "public"
	switch {
	case public && !slices.Contains(openOps, op.ID):
		return fmt.Errorf("%s is declared public; only %s may be", op.ID, strings.Join(openOps, " and "))
	case public != op.Public:
		return fmt.Errorf("%s: x-ceap-object public and security [] must go together", op.ID)
	case public != (op.Right == "none"):
		return fmt.Errorf("%s: right none is only for public operations", op.ID)
	}
	return nil
}

func cutLast(s string) (head, tail string, ok bool) {
	i := strings.LastIndex(s, ":")
	if i < 0 {
		return s, "", false
	}
	return s[:i], s[i+1:], true
}

func exportName(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
