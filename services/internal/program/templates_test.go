package program

import (
	"context"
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
	if strings.Join(names, ",") != "catalog-fill,data-fix,fraud-check,review-request" {
		t.Fatalf("templates = %v", names)
	}
}

func TestReviewRequestDeclaresTheResponseModel(t *testing.T) {
	dir, err := fs.Sub(programs.Templates, "review-request")
	if err != nil {
		t.Fatal(err)
	}
	spec, _ := fs.ReadFile(dir, "program.yaml")
	b, _ := ParseBundle(spec, nil)
	problems, err := ValidateRank(context.Background(), b.Spec, dir, fakeOwners{})
	if err != nil || len(problems) > 0 || b.Spec.Rank.Model != "response-propensity" {
		t.Fatalf("rank %+v problems %v err %v", b.Spec.Rank, problems, err)
	}
}

func TestFraudCheckDeclaresTheFraudModelAndHold(t *testing.T) {
	dir, err := fs.Sub(programs.Templates, "fraud-check")
	if err != nil {
		t.Fatal(err)
	}
	spec, _ := fs.ReadFile(dir, "program.yaml")
	b, _ := ParseBundle(spec, nil)
	problems, err := ValidateRank(context.Background(), b.Spec, dir, fakeOwners{})
	if err != nil || len(problems) > 0 || b.Spec.Rank.Model != "fraud-risk" || b.Spec.Rank.Label != "is_fraud" {
		t.Fatalf("rank %+v problems %v err %v", b.Spec.Rank, problems, err)
	}
	if b.Spec.Dataset != "paysim" || b.Spec.Subject != "transaction_id" || b.Spec.Actions[0].Kind != "hold" {
		t.Fatalf("spec = %+v", b.Spec)
	}
}
