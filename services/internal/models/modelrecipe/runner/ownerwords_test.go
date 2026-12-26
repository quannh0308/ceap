package runner_test

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/plain"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
)

var wrapped = []string{
	"dial tcp 10.0.12.7:443: connect: connection refused",
	"runtime error: invalid memory address or nil pointer dereference",
	"context deadline exceeded",
	"unexpected EOF",
	"write tcp 10.0.0.1:5432->10.0.0.2:443: i/o timeout",
	"open output.json: no such file or directory",
	"'NoneType' object has no attribute 'split'",
	"Container killed by YARN for exceeding memory limits. 12.4 GB of 12 GB physical memory used",
	`pq: relation "x" does not exist`,
	"status 500 Internal Server Error",
	"Code=500 Msg=boom",
	"User: arn:aws:sts::592791080864:assumed-role/ceap-dev-run/x is not authorized to perform: glue:GetTable on resource: arn:aws:glue:us-east-1:592791080864:table/x",
}

func TestAWrappedErrorReachesOnlyTheStepLog(t *testing.T) {
	for _, raw := range wrapped {
		err := runner.Stopped("the job failed", fmt.Errorf("call: %w", errors.New(raw)))
		owner := plain.Failure(err.Error())
		for _, part := range []string{raw, strings.Fields(raw)[0] + " " + strings.Fields(raw)[1]} {
			if strings.Contains(owner, part) {
				t.Errorf("the owner reads the wrapped error %q: %q", raw, owner)
			}
		}
		if !strings.HasPrefix(owner, "The job failed: ") {
			t.Errorf("CEAP's sentence is lost for %q: %q", raw, owner)
		}
		if !strings.Contains(err.Cause, raw) || !strings.HasPrefix(err.Error(), "permanent: ") {
			t.Errorf("the cause or the mark is lost for %q: %+v", raw, err)
		}
	}
}

func TestAnAccessDenialReadsAsTheAccessSentenceWhateverItsWording(t *testing.T) {
	for _, raw := range []string{wrapped[len(wrapped)-1], "AccessDeniedException: no", "status code: 403", "403 Forbidden"} {
		if got := runner.CauseWords(errors.New(raw)); !strings.HasPrefix(got, "access was denied") {
			t.Errorf("CauseWords(%q) = %q", raw, got)
		}
		for _, marked := range []string{"permanent: the job failed: " + raw, raw} {
			if got := plain.Failure(marked); got != plain.DeniedWords("") {
				t.Errorf("Failure(%q) = %q, want the access sentence", marked, got)
			}
			if w, isRaw := plain.Worded(marked, "data", ""); w != plain.DeniedWords("") || !isRaw {
				t.Errorf("Worded(%q) = %q, %v; want the access sentence, logged", marked, w, isRaw)
			}
		}
	}
}

func TestCEAPsOwnErrorsKeepTheirWords(t *testing.T) {
	err := fmt.Errorf("%w: jsonschema: at '/data': missing properties: 'rows'", mr.ErrOutputSchema)
	if got := runner.Stopped("", err).Words; got != mr.ErrOutputSchema.Error() {
		t.Errorf("Stopped of a CEAP error = %q", got)
	}
	inner := runner.Stopped("the pairs are not stored", errors.New("dial tcp 1.2.3.4:443: refused"))
	if got := runner.Stopped("the side input cannot be read", inner).Words; got != "the side input cannot be read: the pairs are not stored: an error CEAP did not expect; the stage's logs have it" {
		t.Errorf("a nested CEAP failure = %q", got)
	}
}

func TestTheOldExpiryTextNeverPanicsAndReadsAsTodaysSentence(t *testing.T) {
	for _, s := range []string{"permanent: expired: no one approved in 7 days", "expired: no one approved in 7 days", "permanent: permanent: expired: no one approved in 7 days"} {
		w, raw := plain.Worded(s, "train", "")
		if raw || !strings.HasSuffix(w, "No one approved this run in 7 days, so it expired.") {
			t.Errorf("Worded(%q) = %q, %v", s, w, raw)
		}
	}
}

// wordFuncs turn an error into CEAP's words; an error passed to one of them never reaches the owner as text.
var wordFuncs = map[string]bool{"CauseWords": true, "Words": true, "callWords": true}

// nameOf is the last name of a type or function expression.
func nameOf(x ast.Expr) string {
	switch v := x.(type) {
	case *ast.Ident:
		return v.Name
	case *ast.SelectorExpr:
		return v.Sel.Name
	}
	return ""
}

func errorNamed(name string) bool {
	l := strings.ToLower(name)
	return l == "err" || l == "e" || l == "cause" || strings.HasSuffix(l, "err")
}

// errorText is an error's text in an expression: a call to Error() on anything but a CEAP sentinel (ErrX), or a value
// named like an error, outside a call that turns it into CEAP's words.
func errorText(e ast.Expr) bool {
	found := false
	ast.Inspect(e, func(n ast.Node) bool {
		switch v := n.(type) {
		case *ast.CallExpr:
			return !wordFuncs[nameOf(v.Fun)]
		case *ast.SelectorExpr:
			found = found || v.Sel.Name == "Error" && !strings.HasPrefix(nameOf(v.X), "Err")
		case *ast.Ident:
			found = found || errorNamed(v.Name)
		}
		return !found
	})
	return found
}

var owners = map[string]bool{"BlockPermanent": true, "RunRefused": true, "Refusal": true, "BlockError": true}

// literalLeak is an owner type's Words field that holds an error's text.
func literalLeak(v *ast.CompositeLit) (ast.Node, bool) {
	if !owners[nameOf(v.Type)] {
		return nil, false
	}
	for _, el := range v.Elts {
		if kv, ok := el.(*ast.KeyValueExpr); ok && fmt.Sprint(kv.Key) == "Words" && errorText(kv.Value) {
			return kv, true
		}
	}
	return nil, false
}

// refusalLeak is an endpoint refusal whose arguments hold an error's text.
func refusalLeak(v *ast.CallExpr) (ast.Node, bool) {
	if nameOf(v.Fun) != "refuse" {
		return nil, false
	}
	for _, a := range v.Args {
		if errorText(a) {
			return a, true
		}
	}
	return nil, false
}

// leaks is where a file puts an error's text into owner words.
func leaks(fset *token.FileSet, path string, f *ast.File) []string {
	var out []string
	ast.Inspect(f, func(n ast.Node) bool {
		var at ast.Node
		var bad bool
		switch v := n.(type) {
		case *ast.CompositeLit:
			at, bad = literalLeak(v)
		case *ast.CallExpr:
			at, bad = refusalLeak(v)
			bad = bad && strings.Contains(path, "endpointcall")
		}
		if bad {
			out = append(out, fmt.Sprintf("%s puts an error's text into owner words", fset.Position(at.Pos())))
		}
		return true
	})
	return out
}

func TestNoCallSitePutsAnErrorsTextIntoOwnerWords(t *testing.T) {
	root, _ := filepath.Abs("../../../..")
	fset := token.NewFileSet()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		for _, l := range leaks(fset, path, f) {
			t.Error(l)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
