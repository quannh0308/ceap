package program

import (
	"io/fs"
	"path"
	"strings"
	"testing"

	"github.com/quannh0308/ceap/programs"
)

func TestEveryTemplatePassesTheRules(t *testing.T) {
	dirs, err := fs.ReadDir(programs.Templates, ".")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, d := range dirs {
		names = append(names, d.Name())
		spec, err := fs.ReadFile(programs.Templates, path.Join(d.Name(), "program.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		b, problems := ParseBundle(spec, nil)
		if len(problems) > 0 || b.Spec.Program != d.Name() {
			t.Fatalf("%s: program %q, problems %v", d.Name(), b.Spec.Program, problems)
		}
		sql, err := fs.ReadFile(programs.Templates, path.Join(d.Name(), b.Spec.Gaps))
		if err != nil {
			t.Fatal(err)
		}
		b.GapsSQL = strings.ReplaceAll(string(sql), "{{subject}}", b.Spec.Subject)
		if problems, _ := ValidateRules(b); len(problems) > 0 {
			t.Fatalf("%s: problems %v", d.Name(), problems)
		}
	}
	if strings.Join(names, ",") != "catalog-fill,review-request" {
		t.Fatalf("templates = %v", names)
	}
}
