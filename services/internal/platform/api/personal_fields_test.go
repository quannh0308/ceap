package api

import (
	"go/ast"
	"go/parser"
	"go/token"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// personalResponses names every success response that carries a personal field, and how a grant holder gets it.
var personalResponses = map[string]string{
	"GetDataset200JSONResponse":         "hidden: schema.personal dropped, personalHidden set",
	"GetDatasetInsights200JSONResponse": "hidden: roles.personalData emptied, personalHidden set",
	"PatchDatasetSchema200JSONResponse": "kept: the call needs build, which no grant gives",
	"ListPacks200JSONResponse":          "kept: a pack's role definitions, not a finding on any dataset",
	"ListDataNeeds200JSONResponse":      "kept: the kind of a column someone asks for, not a finding on the dataset's rows",
	"RequestDataNeed200JSONResponse":    "kept: the call needs analyse, which a grant gives; the same suggested column kind",
	"ReviewDataNeed200JSONResponse":     "kept: the call needs approve, which no grant gives",
	"GetHomeReads200JSONResponse":       "as its parts: each insights and needs part is the guarded GetDatasetInsights or ListDataNeeds response",
}

func TestEveryResponseWithAPersonalFieldIsListed(t *testing.T) {
	types := readGenTypes(t)
	var found []string
	for name, e := range types {
		if strings.HasSuffix(name, "JSONResponse") && strings.Contains(name, "20") && carriesPersonal(types, e, map[string]bool{}) {
			found = append(found, name)
		}
	}
	slices.Sort(found)
	var listed []string
	for name := range personalResponses {
		listed = append(listed, name)
	}
	slices.Sort(listed)
	if !slices.Equal(found, listed) {
		t.Errorf("responses with a personal field: %v, listed: %v", found, listed)
	}
}

func readGenTypes(t *testing.T) map[string]ast.Expr {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), "gen/server.gen.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	types := map[string]ast.Expr{}
	for _, d := range f.Decls {
		g, ok := d.(*ast.GenDecl)
		if !ok {
			continue
		}
		for _, s := range g.Specs {
			if ts, ok := s.(*ast.TypeSpec); ok {
				types[ts.Name.Name] = ts.Type
			}
		}
	}
	return types
}

func carriesPersonal(types map[string]ast.Expr, e ast.Expr, seen map[string]bool) bool {
	switch x := e.(type) {
	case *ast.StarExpr:
		return carriesPersonal(types, x.X, seen)
	case *ast.ArrayType:
		return carriesPersonal(types, x.Elt, seen)
	case *ast.MapType:
		return carriesPersonal(types, x.Value, seen)
	case *ast.Ident:
		t, ok := types[x.Name]
		if !ok || seen[x.Name] {
			return false
		}
		seen[x.Name] = true
		return carriesPersonal(types, t, seen)
	case *ast.StructType:
		return slices.ContainsFunc(x.Fields.List, func(fl *ast.Field) bool {
			return personalTag(fl) && !hiddenFlag(fl) || carriesPersonal(types, fl.Type, seen)
		})
	}
	return false
}

func personalTag(fl *ast.Field) bool {
	if fl.Tag == nil {
		return false
	}
	name, _, _ := strings.Cut(reflect.StructTag(strings.Trim(fl.Tag.Value, "`")).Get("json"), ",")
	return strings.HasPrefix(name, "personal")
}

func hiddenFlag(fl *ast.Field) bool {
	return len(fl.Names) == 1 && fl.Names[0].Name == "PersonalHidden"
}
