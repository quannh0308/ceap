package dynexpr

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestReservedFindsBareReservedNamesOnly(t *testing.T) {
	cases := []struct {
		expr string
		want []string
	}{
		{expr: "SET hidden = :h", want: []string{"hidden"}},
		{expr: "SET #h = :h", want: nil},
		{expr: "SET #s = :to, reason = :r", want: nil},
		{expr: "ADD #used :one SET #cap = :cap, #ttl = :ttl", want: nil},
		{expr: "attribute_exists(sk) AND status = :s", want: []string{"status"}},
		{expr: "SET usesLeft = usesLeft - :one", want: nil},
		{expr: "SET measure = :m, measuredAt = :a", want: nil},
		{expr: "SET version = :v, data = :d", want: []string{"data"}},
		{expr: "begins_with(sk, :p) AND #name = 'name' OR ttl > :n", want: []string{"ttl"}},
	}
	for _, c := range cases {
		if got := Reserved(c.expr); !slices.Equal(got, c.want) {
			t.Errorf("Reserved(%q) = %v, want %v", c.expr, got, c.want)
		}
	}
}

var expressionKeys = []string{"UpdateExpression", "ConditionExpression", "KeyConditionExpression", "FilterExpression", "ProjectionExpression"}

// reservedIn lists the DynamoDB expressions in one Go file that name a reserved word without a #name.
func reservedIn(fset *token.FileSet, file *ast.File) []string {
	var bad []string
	ast.Inspect(file, func(n ast.Node) bool {
		kv, ok := n.(*ast.KeyValueExpr)
		if !ok {
			return true
		}
		if key, ok := kv.Key.(*ast.Ident); !ok || !slices.Contains(expressionKeys, key.Name) {
			return true
		}
		if words := Reserved(literalText(kv.Value)); len(words) > 0 {
			bad = append(bad, fset.Position(kv.Pos()).String()+": "+strings.Join(words, ", "))
		}
		return true
	})
	return bad
}

// literalText joins the string literals an expression is built from.
func literalText(e ast.Expr) string {
	var b strings.Builder
	ast.Inspect(e, func(m ast.Node) bool {
		if lit, ok := m.(*ast.BasicLit); ok && lit.Kind == token.STRING {
			s, _ := strconv.Unquote(lit.Value)
			b.WriteString(s + " ")
		}
		return true
	})
	return b.String()
}

// TestNoExpressionInTheCodeNamesAReservedWord reads every expression string CEAP's Go code builds for DynamoDB and
// fails when one names a reserved word without a #name, the class of bug that made a recipe's Hide fail on dev.
func TestNoExpressionInTheCodeNamesAReservedWord(t *testing.T) {
	root := filepath.Join("..", "..", "..", "..")
	fset := token.NewFileSet()
	var bad []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.Contains(path, string(filepath.Separator)+"gen"+string(filepath.Separator)) {
			return err
		}
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		bad = append(bad, reservedIn(fset, file)...)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(bad) > 0 {
		t.Fatalf("expressions name reserved words without #names:\n%s", strings.Join(bad, "\n"))
	}
}
