package llm

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/quannh0308/ceap/services/internal/ingest/personal"
)

func text(v string) *string { return &v }

func TestMaskValue(t *testing.T) {
	tests := []struct{ in, want string }{
		{"85123A", "#####A"},
		{"a.b@x.org", "a.a@a.aaa"},
		{"+44 20 7946", "+## ## ####"},
		{"Über", "Aaaa"},
		{"", ""},
		{strings.Repeat("x", 30), strings.Repeat("a", 24)},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			if got := MaskValue(tt.in); got != tt.want {
				t.Fatalf("MaskValue(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestAMaskedShapeNeverReadsAsAPersonalValue(t *testing.T) {
	stamps := []string{"2017-10-02 10:56:33", "2018-07-24 20:41:37", "1995-03-24", "+44 20 7946 0958", "0049 30 1234567", "e481f51cbdc54678b7cc49136f2d6af7"}
	in := PromptInput{Columns: []Column{{Name: "at", Type: "string", RowCount: 99, DistinctCount: 99}}}
	for _, v := range stamps {
		in.Rows = append(in.Rows, []string{v})
	}
	p, err := BuildSchemaPrompt(in)
	if err != nil {
		t.Fatal(err)
	}
	if kind, found := personal.FindInText(p.User); found {
		t.Fatalf("the masked prompt reads as %s: %s", kind, p.User)
	}
}

func TestLargeCountsAndOddTimesNeverReadAsAPhone(t *testing.T) {
	first, last := "1973-05-09 09:17:59", "2253-08-23 07:56:38"
	in := PromptInput{Columns: []Column{
		{Name: "pickup", Type: "timestamp", RowCount: 962681221, NullCount: 0, DistinctCount: 167450406, Min: &first, Max: &last},
		{Name: "fare", Type: "double", RowCount: 962681221, DistinctCount: 14619879},
	}}
	p, err := BuildSchemaPrompt(in)
	if err != nil {
		t.Fatal(err)
	}
	if kind, found := personal.FindInText(p.User); found {
		t.Fatalf("the prompt reads as %s: %s", kind, p.User)
	}
	if !strings.Contains(p.User, `"rowCount":"962,681,221"`) || !strings.Contains(p.User, `"nullCount":"0"`) {
		t.Fatalf("counts are written with separators: %s", p.User)
	}
}

func policyInput() PromptInput {
	return PromptInput{
		Columns: []Column{
			{Name: "country", Type: "string", DistinctCount: 6, Min: text("France"), Max: text("Spain"), TopValues: []string{"Spain"}, Safe: true},
			{Name: "description", Type: "string", DistinctCount: 401, Min: text("Box"), Max: text("Zinc"), TopValues: []string{"Zinc"}, Safe: true},
			{Name: "price", Type: "double", DistinctCount: 344, Min: text("0.5"), Max: text("12.5"), Mean: text("3.4"), TopValues: []string{"3.42"}},
			{Name: "customer_id", Type: "string", DistinctCount: 3, Min: text("C1"), Max: text("C9"), TopValues: []string{"C1"}, Safe: true, PII: true},
		},
		Rows: [][]string{{"Spain", "Zinc", "3.42", "C1"}, {"France"}},
	}
}

func TestMaskColumnsFollowsThePolicy(t *testing.T) {
	in := policyInput()
	got := MaskColumns(in)
	want := PromptInput{
		Columns: []Column{
			in.Columns[0],
			{Name: "description", Type: "string", DistinctCount: 401, Min: text("Aaa"), Max: text("Aaaa"), TopValues: []string{"Aaaa"}, Safe: true},
			{Name: "price", Type: "double", DistinctCount: 344, Min: text("0.5"), Max: text("12.5"), Mean: text("3.4"), TopValues: []string{"#.##"}},
			{Name: "customer_id", Type: "string", DistinctCount: 3, TopValues: []string{"A#"}, Safe: true, PII: true},
		},
		Rows: [][]string{{"Spain", "Aaaa", "#.##", "A#"}, {"France"}},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("masked (-want +got):\n%s", diff)
	}
	if in.Rows[0][1] != "Zinc" || in.Columns[1].TopValues[0] != "Zinc" {
		t.Fatal("MaskColumns changed its input")
	}
}

func TestBuildSchemaPromptMasksAndNamesColumns(t *testing.T) {
	p, err := BuildSchemaPrompt(policyInput())
	if err != nil {
		t.Fatal(err)
	}
	for _, leaked := range []string{"Zinc", "C1", "3.42", "C9"} {
		if strings.Contains(p.User, leaked) {
			t.Fatalf("prompt contains %q: %s", leaked, p.User)
		}
	}
	if !strings.Contains(p.User, `"Spain"`) || !strings.Contains(p.System, SchemaToolName) {
		t.Fatalf("prompt = %+v", p)
	}
	if diff := cmp.Diff([]string{"country", "description", "price", "customer_id"}, p.Columns); diff != "" {
		t.Fatalf("columns (-want +got):\n%s", diff)
	}
}

func TestBuildSchemaPromptLimits(t *testing.T) {
	rows := make([][]string, 21)
	tests := []struct {
		name string
		in   PromptInput
		want error
	}{
		{"20 rows", PromptInput{Columns: []Column{{Name: "a", Type: "string"}}, Rows: rows[:20]}, nil},
		{"21 rows", PromptInput{Columns: []Column{{Name: "a", Type: "string"}}, Rows: rows}, ErrTooManyRows},
		{"too long", PromptInput{Columns: []Column{{Name: strings.Repeat("n", MaxPromptChars), Type: "string"}}}, ErrPromptTooLong},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := BuildSchemaPrompt(tt.in)
			if !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestSchemaPromptAsksForOneSharedExpectedRule(t *testing.T) {
	for _, want := range []string{"propose ONE expected rule that names both", "quantity < 0 AND invoice LIKE 'C%'"} {
		if !strings.Contains(schemaSystemText, want) {
			t.Fatalf("prompt lacks %q", want)
		}
	}
}
