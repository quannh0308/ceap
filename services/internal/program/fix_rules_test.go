package program

import (
	"context"
	"errors"
	"io/fs"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/quannh0308/ceap/programs"
)

func dataFixSpec(t *testing.T) Spec {
	t.Helper()
	data, err := fs.ReadFile(programs.Templates, "data-fix/program.yaml")
	if err != nil {
		t.Fatal(err)
	}
	b, problems := ParseBundle(data, nil)
	if len(problems) > 0 {
		t.Fatalf("problems = %v", problems)
	}
	return b.Spec
}

func TestDataFixDeclaresFixThenRoute(t *testing.T) {
	s := dataFixSpec(t)
	fix, route := s.Actions[0], s.Actions[1]
	if fix.Job != "ceap-{{stage}}-taxi-load" || *fix.MaxAttempts != 2 || fix.Arguments["--partition_day"] != "{{subject}}" {
		t.Fatalf("fix = %+v", fix)
	}
	if route.Mode != "mcp" || route.Server != "github" || route.Tool != "create_issue" || route.Arguments["title"] == "" {
		t.Fatalf("route = %+v", route)
	}
}

func TestFixAndRouteRules(t *testing.T) {
	zero, four := 0, 4
	cases := []struct {
		name   string
		change func(*Spec)
		want   []Problem
	}{
		{"valid", func(*Spec) {}, nil},
		{"no job", func(s *Spec) { s.Actions[0].Job = "" }, []Problem{{"actions[0].job", "is required for a fix action"}}},
		{"no attempts", func(s *Spec) { s.Actions[0].MaxAttempts = nil }, []Problem{{"actions[0].max_attempts", "must be between 1 and 3"}}},
		{"zero attempts", func(s *Spec) { s.Actions[0].MaxAttempts = &zero }, []Problem{{"actions[0].max_attempts", "must be between 1 and 3"}}},
		{"four attempts", func(s *Spec) { s.Actions[0].MaxAttempts = &four }, []Problem{{"actions[0].max_attempts", "must be between 1 and 3"}}},
		{"mode", func(s *Spec) { s.Actions[1].Mode = "email" }, []Problem{{"actions[1].mode", "must be one of webhook, mcp"}}},
		{"server", func(s *Spec) { s.Actions[1].Server = "" }, []Problem{{"actions[1].server", "is required when mode is mcp"}}},
		{"tool", func(s *Spec) { s.Actions[1].Tool = "" }, []Problem{{"actions[1].tool", "is required when mode is mcp"}}},
		{"webhook needs no tool", func(s *Spec) { s.Actions[1].Mode, s.Actions[1].Tool, s.Actions[1].Server = "webhook", "", "" }, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := dataFixSpec(t)
			tc.change(&s)
			problems, _ := ValidateRules(Bundle{Spec: s, GapsSQL: "SELECT 'x' AS subject, 'partition' AS field FROM {{dataset}}"})
			if diff := cmp.Diff(tc.want, problems); diff != "" {
				t.Fatal(diff)
			}
		})
	}
}

func TestCheckJobs(t *testing.T) {
	cases := []struct {
		job, stage string
		ok         bool
	}{
		{"ceap-{{stage}}-taxi-load", "dev", true},
		{"ceap-dev-taxi-load", "dev", true},
		{"ceap-dev-taxi-load", "prod", false},
		{"other-dev-taxi-load", "dev", false},
		{"ceap-{{stage}}-taxi-load", "", false},
		{"ceap-devx-load", "dev", false},
	}
	for _, tc := range cases {
		s := Spec{Actions: []Action{{Kind: "ask"}, {Kind: "fix", Job: tc.job}}}
		err := CheckJobs(s, tc.stage)
		if (err == nil) != tc.ok {
			t.Fatalf("%s in %q: err %v", tc.job, tc.stage, err)
		}
		if err != nil && (!errors.Is(err, ErrJobNotAllowed) || !strings.Contains(err.Error(), "actions[1].job")) {
			t.Fatalf("err = %v", err)
		}
	}
}

func TestCreateProgramRejectsAJobOutsideTheStage(t *testing.T) {
	fix := "  - kind: fix\n    job: ceap-prod-taxi-load\n    max_attempts: 1\nchoose:"
	spec := strings.Replace(catalogFillYAML, "choose:", fix, 1)
	_, err := CreateProgram(context.Background(), &memStore{}, retailReader(), Submission{SpecYAML: spec, GapsSQL: validGapsSQL, Actor: "a", Stage: "dev", Now: submitted})
	if !errors.Is(err, ErrJobNotAllowed) {
		t.Fatalf("err = %v", err)
	}
}
