package program

import (
	"context"
	"io/fs"
	"path"
	"slices"
	"strings"
	"testing"

	"github.com/quannh0308/ceap/apps"
)

func TestEveryTemplatePassesTheRules(t *testing.T) {
	files, err := fs.Glob(apps.Catalog, "*/*/program.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, file := range files {
		spec, err := fs.ReadFile(apps.Catalog, file)
		if err != nil {
			t.Fatal(err)
		}
		b, problems := ParseBundle(spec, nil)
		if len(problems) > 0 || !strings.HasPrefix(b.Spec.Program, strings.Split(file, "/")[0]) {
			t.Fatalf("%s: program %q, problems %v", file, b.Spec.Program, problems)
		}
		names = append(names, b.Spec.Program)
		sql, err := fs.ReadFile(apps.Catalog, path.Join(path.Dir(file), b.Spec.Gaps))
		if err != nil {
			t.Fatal(err)
		}
		b.GapsSQL = strings.ReplaceAll(string(sql), "{{subject}}", b.Spec.Subject)
		if problems, _ := ValidateRules(b); len(problems) > 0 {
			t.Fatalf("%s: problems %v", file, problems)
		}
	}
	slices.Sort(names)
	if strings.Join(names, ",") != "catalog-fill,catalog-fill-grounded,customer-value,customer-value-dormant,customer-value-reward,data-fix,fraud-check,review-request" {
		t.Fatalf("templates = %v", names)
	}
}

func TestReviewRequestDeclaresTheResponseModel(t *testing.T) {
	dir, err := fs.Sub(catalogTemplates{}, "review-request")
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
	dir, err := fs.Sub(catalogTemplates{}, "fraud-check")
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
