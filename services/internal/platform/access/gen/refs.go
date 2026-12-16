package main

import (
	"fmt"
	"slices"
	"strings"
)

const refPrefix = "#/components/schemas/"

// buildRef turns one declaration into the Go expression that reads the object id from the request object.
func buildRef(doc *document, op *Operation, form, right string, params []string, body map[string]any) ([]Ref, error) {
	if slices.Contains(whole, form) {
		if form == "public" {
			return nil, nil
		}
		return []Ref{{Kind: form, Right: right}}, nil
	}
	kind, source, ok := strings.Cut(form, ":")
	if !ok || !slices.Contains(objectKinds, kind) {
		return nil, fmt.Errorf("object %q must be one of %s or <kind>:<source> with kind one of %s", form, strings.Join(whole, ", "), strings.Join(objectKinds, ", "))
	}
	r := Ref{Kind: kind, Right: right}
	if err := readAnyKind(&r, form, source, params); err != nil {
		return nil, err
	}
	switch {
	case source == "new":
		if !slices.Contains(ownedKinds, kind) || body == nil {
			return nil, fmt.Errorf("%s:new needs an owned kind and a request body", kind)
		}
		r.Form, op.Owns = "FormNew", "response"
	case strings.HasPrefix(source, "path.") && strings.HasSuffix(source, ":create"):
		return pathCreateRef(doc, op, r, form, source, params, body)
	case strings.HasPrefix(source, "path."):
		return pathRef(r, form, strings.TrimPrefix(source, "path."), params)
	case strings.HasPrefix(source, "body."):
		if err := bodyRef(doc, op, &r, strings.TrimPrefix(source, "body."), body); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("object %q: the source must be path.<param>, body.<field> or new", form)
	}
	if hasProperty(doc, body, "unit") && r.Form != "" {
		r.Unit = bodyExpr(op, "deref(b.Unit)")
	}
	return []Ref{r}, nil
}

// pathCreateRef reads a path id that may name a new object, which then goes to the picked unit.
func pathCreateRef(doc *document, op *Operation, r Ref, form, source string, params []string, body map[string]any) ([]Ref, error) {
	if !slices.Contains(ownedKinds, r.Kind) || r.Right != "build" {
		return nil, fmt.Errorf("object %q: :create needs an owned kind and the build right", form)
	}
	refs, err := pathRef(r, form, strings.TrimSuffix(strings.TrimPrefix(source, "path."), ":create"), params)
	if err != nil {
		return nil, err
	}
	refs[0].Form, op.Owns = "FormCreate", "created"
	if hasProperty(doc, body, "unit") {
		refs[0].Unit = bodyExpr(op, "deref(b.Unit)")
	}
	return refs, nil
}

func pathRef(r Ref, form, p string, params []string) ([]Ref, error) {
	if !slices.Contains(params, p) {
		return nil, fmt.Errorf("object %q names path parameter %s, which the operation does not have", form, p)
	}
	r.Expr, r.Field = "string(req."+exportName(p)+")", p
	return []Ref{r}, nil
}

func readAnyKind(r *Ref, form, source string, params []string) error {
	if r.Kind != "any" {
		return nil
	}
	if !slices.Contains(params, "kind") || !strings.HasPrefix(source, "path.") {
		return fmt.Errorf("object %q needs a path parameter kind and an id from the path", form)
	}
	r.KindExpr = "string(req.Kind)"
	return nil
}

func bodyRef(doc *document, op *Operation, r *Ref, field string, body map[string]any) error {
	segs := strings.Split(field, ".")
	if err := checkRequired(doc, body, segs); err != nil {
		return fmt.Errorf("body.%s: %w", field, err)
	}
	goPath := make([]string, len(segs))
	for i, s := range segs {
		goPath[i] = exportName(s)
	}
	r.Expr, r.Field = bodyExpr(op, "string(b."+strings.Join(goPath, ".")+")"), segs[len(segs)-1]
	switch {
	case r.Kind == "program" && field == "specYaml":
		r.Form, op.Owns = "FormSpec", "created"
	case field == "id" && (r.Right == "build" || r.Right == "approve") && slices.Contains(ownedKinds, r.Kind):
		r.Form, op.Owns = "FormCreate", "created"
	}
	return nil
}

func bodyExpr(op *Operation, get string) string {
	return "text(req.Body, func(b *gen." + op.GoName + "JSONRequestBody) string { return " + get + " })"
}

func checkRequired(doc *document, schema map[string]any, segs []string) error {
	for _, s := range segs {
		schema = resolveSchema(doc, schema)
		if schema == nil {
			return fmt.Errorf("the request has no body object at %s", s)
		}
		props, _ := schema["properties"].(map[string]any)
		next, ok := props[s].(map[string]any)
		if !ok {
			return fmt.Errorf("no property %s", s)
		}
		if !slices.Contains(readStrings(schema["required"]), s) {
			return fmt.Errorf("property %s must be required", s)
		}
		schema = next
	}
	return nil
}

func hasProperty(doc *document, schema map[string]any, name string) bool {
	schema = resolveSchema(doc, schema)
	props, _ := schema["properties"].(map[string]any)
	_, ok := props[name]
	return ok
}

func resolveSchema(doc *document, schema map[string]any) map[string]any {
	ref, ok := schema["$ref"].(string)
	if !ok {
		return schema
	}
	out, _ := doc.Components["schemas"][strings.TrimPrefix(ref, refPrefix)].(map[string]any)
	return out
}

func readBody(raw any) map[string]any {
	body, _ := raw.(map[string]any)
	content, _ := body["content"].(map[string]any)
	media, _ := content["application/json"].(map[string]any)
	schema, _ := media["schema"].(map[string]any)
	return schema
}

func readParams(doc *document, item, raw map[string]any) []string {
	var out []string
	for _, list := range []any{item["parameters"], raw["parameters"]} {
		items, _ := list.([]any)
		for _, p := range items {
			m, _ := p.(map[string]any)
			if ref, ok := m["$ref"].(string); ok {
				m, _ = doc.Components["parameters"][strings.TrimPrefix(ref, "#/components/parameters/")].(map[string]any)
			}
			if m["in"] == "path" {
				name, _ := m["name"].(string)
				out = append(out, name)
			}
		}
	}
	return out
}

func readStrings(v any) []string {
	items, _ := v.([]any)
	out := make([]string, 0, len(items))
	for _, it := range items {
		if s, ok := it.(string); ok {
			out = append(out, s)
		}
	}
	return out
}
