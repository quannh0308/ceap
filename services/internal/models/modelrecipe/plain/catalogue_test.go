package plain

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

var (
	goVerb     = regexp.MustCompile(`%[-+# 0]*(?:\d+|\*)?(?:\.\d+)?[vTtbcdoOqxXUeEfFgGsp]|\$\d+|\$\{\w+\}`)
	twoWords   = regexp.MustCompile(`[A-Za-z]{2,}\W+[A-Za-z]{2,}`)
	fragLetter = regexp.MustCompile(`[A-Za-z]`)
)

// specConsts adds a const spec's string values to out, by name.
func specConsts(vs *ast.ValueSpec, out map[string]string) {
	for i, id := range vs.Names {
		if i >= len(vs.Values) {
			continue
		}
		if lit, ok := vs.Values[i].(*ast.BasicLit); ok && lit.Kind == token.STRING {
			out[id.Name], _ = strconv.Unquote(lit.Value)
		}
	}
}

// packageConsts is every string constant a package declares, by name, so a template can name its text.
func packageConsts(files []*ast.File) map[string]string {
	out := map[string]string{}
	for _, f := range files {
		for _, d := range f.Decls {
			g, ok := d.(*ast.GenDecl)
			if !ok || g.Tok != token.CONST {
				continue
			}
			for _, sp := range g.Specs {
				specConsts(sp.(*ast.ValueSpec), out)
			}
		}
	}
	return out
}

// template is a string expression as a template: literals and the package's constants as text, a format verb or any
// other value as a slot.
func template(e ast.Expr, consts map[string]string) (string, bool) {
	switch v := e.(type) {
	case *ast.BasicLit:
		if v.Kind != token.STRING {
			return "", false
		}
		s, err := strconv.Unquote(v.Value)
		return goVerb.ReplaceAllString(strings.ReplaceAll(s, "%%", "%"), "{}"), err == nil
	case *ast.Ident:
		s, ok := consts[v.Name]
		return s, ok
	case *ast.BinaryExpr:
		if v.Op != token.ADD {
			return "", false
		}
		l, lok := template(v.X, consts)
		r, rok := template(v.Y, consts)
		if !lok && !rok {
			return "", false
		}
		return slotIf(l, lok) + slotIf(r, rok), true
	}
	return "", false
}

func slotIf(s string, ok bool) string {
	if ok {
		return s
	}
	return "{}"
}

// fragments is a template split where the guard splits owner words, each folded as the guard compares them.
func fragments(t string) []string {
	var out []string
	for _, part := range separators.Split(strings.ReplaceAll(t, "\n", " "), -1) {
		part = strings.TrimSpace(strings.TrimRight(strings.TrimSpace(part), "."))
		if part != "" && len(part) <= 300 && fragLetter.MatchString(part) {
			out = append(out, fold(part))
		}
	}
	return out
}

// goPackages is every non-test, non-generated Go file under services/, parsed and grouped by package directory.
func goPackages(t *testing.T) map[string][]*ast.File {
	t.Helper()
	root, _ := filepath.Abs("../../../..")
	byDir := map[string][]*ast.File{}
	fset := token.NewFileSet()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || strings.Contains(path, "/gen/") {
			return err
		}
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err == nil {
			byDir[filepath.Dir(path)] = append(byDir[filepath.Dir(path)], f)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return byDir
}

// addFragments adds every sentence fragment of a file's string expressions to found.
func addFragments(f *ast.File, consts map[string]string, found map[string]bool) {
	ast.Inspect(f, func(n ast.Node) bool {
		e, ok := n.(ast.Expr)
		if !ok {
			return true
		}
		if s, ok := template(e, consts); ok && twoWords.MatchString(s) {
			for _, frag := range fragments(s) {
				found[frag] = true
			}
		}
		return true
	})
}

// goCatalogue is every sentence fragment CEAP's Go code (services/, not tests or generated code) can write.
func goCatalogue(t *testing.T) string {
	t.Helper()
	found := map[string]bool{}
	for _, files := range goPackages(t) {
		consts := packageConsts(files)
		for _, f := range files {
			addFragments(f, consts, found)
		}
	}
	keys := slices.Sorted(maps.Keys(found))
	return strings.Join(keys, "\n") + "\n"
}

func TestTheSentenceCatalogueIsCurrent(t *testing.T) {
	got := goCatalogue(t)
	if os.Getenv("UPDATE") == "1" {
		if err := os.WriteFile("catalogue_go.txt", []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if want, _ := os.ReadFile("catalogue_go.txt"); string(want) != got {
		t.Fatal("catalogue_go.txt is not current: run UPDATE=1 go test -run TestTheSentenceCatalogueIsCurrent ./internal/models/modelrecipe/plain/")
	}
}
