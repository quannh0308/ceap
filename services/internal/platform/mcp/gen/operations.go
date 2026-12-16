package main

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"go.yaml.in/yaml/v4"
)

const accessRead = "read"

var methods = []string{"get", "post", "put", "patch", "delete"}

type Param struct {
	Name   string
	GoName string
	GoType string
	Schema any
}

type Operation struct {
	Tool         string
	Access       string
	OperationID  string
	Method       string
	Path         string
	Summary      string
	PathParams   []Param
	QueryParams  []Param
	Body         any
	BodyRequired bool
	Defs         map[string]any
}

type document struct {
	Paths      map[string]map[string]any `yaml:"paths"`
	Components map[string]map[string]any `yaml:"components"`
}

func LoadTaggedOperations(spec []byte) ([]Operation, error) {
	var doc document
	if err := yaml.Unmarshal(spec, &doc); err != nil {
		return nil, fmt.Errorf("parse spec: %w", err)
	}
	var ops []Operation
	for path, item := range doc.Paths {
		shared := readList(item["parameters"])
		for _, method := range methods {
			raw, ok := item[method].(map[string]any)
			if !ok || raw["x-mcp-tool"] == nil {
				continue
			}
			op, err := buildOperation(&doc, path, method, raw, shared)
			if err != nil {
				return nil, err
			}
			ops = append(ops, op)
		}
	}
	sort.Slice(ops, func(i, j int) bool {
		return ops[i].Tool < ops[j].Tool || ops[i].Tool == ops[j].Tool && ops[i].OperationID < ops[j].OperationID
	})
	return ops, nil
}

func buildOperation(doc *document, path, method string, raw map[string]any, shared []any) (Operation, error) {
	id, _ := raw["operationId"].(string)
	op := Operation{Method: strings.ToUpper(method), Path: path, OperationID: exportName(id)}
	op.Tool, _ = raw["x-mcp-tool"].(string)
	op.Access, _ = raw["x-mcp-access"].(string)
	op.Summary, _ = raw["summary"].(string)
	if op.Tool == "" || id == "" {
		return Operation{}, fmt.Errorf("%s %s: x-mcp-tool and operationId must be strings", op.Method, path)
	}
	for _, p := range append(append([]any{}, shared...), readList(raw["parameters"])...) {
		param, in, err := resolveParam(doc, p)
		if err != nil {
			return Operation{}, fmt.Errorf("%s: %w", op.OperationID, err)
		}
		switch in {
		case "path":
			op.PathParams = append(op.PathParams, param)
		case "query":
			op.QueryParams = append(op.QueryParams, param)
		}
	}
	op.Body, op.BodyRequired = readBody(raw["requestBody"])
	op.Defs = collectDefs(op.Body, doc.Components["schemas"], map[string]any{})
	return op, nil
}

func resolveParam(doc *document, p any) (Param, string, error) {
	m, _ := p.(map[string]any)
	goType := "string"
	if ref, ok := m["$ref"].(string); ok {
		name := strings.TrimPrefix(ref, "#/components/parameters/")
		resolved, found := doc.Components["parameters"][name].(map[string]any)
		if !found {
			return Param{}, "", fmt.Errorf("unknown parameter %s", ref)
		}
		m, goType = resolved, "gen."+name
	}
	name, _ := m["name"].(string)
	in, _ := m["in"].(string)
	if name == "" {
		return Param{}, "", errors.New("parameter without a name")
	}
	return Param{Name: name, GoName: exportName(name), GoType: goType, Schema: m["schema"]}, in, nil
}

func readBody(raw any) (any, bool) {
	body, ok := raw.(map[string]any)
	if !ok {
		return nil, false
	}
	required, _ := body["required"].(bool)
	content, _ := body["content"].(map[string]any)
	media, _ := content["application/json"].(map[string]any)
	return media["schema"], required
}

func readList(v any) []any {
	list, _ := v.([]any)
	return list
}

func exportName(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func CheckOperations(ops []Operation) error {
	var problems []error
	seen := map[string]string{}
	for i := range ops {
		op := &ops[i]
		if first, dup := seen[op.Tool]; dup {
			problems = append(problems, fmt.Errorf("tool %s is used by %s and %s", op.Tool, first, op.OperationID))
		}
		seen[op.Tool] = op.OperationID
		switch op.Access {
		case accessRead:
		case "":
			problems = append(problems, fmt.Errorf("%s tags tool %s without x-mcp-access: read", op.OperationID, op.Tool))
		default:
			problems = append(problems, fmt.Errorf("%s has x-mcp-access %q; only read is allowed", op.OperationID, op.Access))
		}
	}
	return errors.Join(problems...)
}
