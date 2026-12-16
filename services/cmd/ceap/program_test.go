package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/platform/client"
	"github.com/quannh0308/ceap/services/internal/platform/client/gen"
)

const cliSpec = `program: catalog-fill
dataset: online_retail
gaps: gaps.sql
subject: stock_code
actions: [{ kind: route, mode: webhook }]
holdout: 0.1
success: time_to_fix
`

func writeProgramDir(t *testing.T, spec, sql string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "program.yaml"), []byte(spec), 0o600); err != nil {
		t.Fatal(err)
	}
	if sql != "" {
		if err := os.WriteFile(filepath.Join(dir, "gaps.sql"), []byte(sql), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestValidateProgram(t *testing.T) {
	tests := []struct {
		name, spec, sql string
		code            int
		out             string
	}{
		{"valid", cliSpec, "SELECT 1 FROM {{dataset}}", 0, ""},
		{"rules", strings.Replace(cliSpec, "0.1", "0.9", 1), "SELECT 1", 1,
			"gaps: must read the dataset through {{dataset}}\nholdout: must be between 0.01 and 0.5\n"},
		{"parse", cliSpec + "owner: me\n", "SELECT 1 FROM {{dataset}}", 1, "owner: is not a known key (line 8, column 1)\n"},
		{"bad gaps name", strings.Replace(cliSpec, "gaps.sql", "../x.sql", 1), "", 1,
			"gaps: must name a .sql file that matches ^[a-z0-9][a-z0-9_-]{0,63}\\.sql$\ngaps: must be one SELECT or WITH statement\ngaps: must read the dataset through {{dataset}}\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			code := validateProgram(writeProgramDir(t, tt.spec, tt.sql), &out, &errOut)
			if code != tt.code || out.String() != tt.out {
				t.Fatalf("code %d, out %q, stderr %q", code, out.String(), errOut.String())
			}
		})
	}
}

func TestValidateProgramNeedsTheFiles(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := validateProgram(t.TempDir(), &out, &errOut); code != 1 || !strings.Contains(errOut.String(), "program.yaml") {
		t.Fatalf("code %d, stderr %q", code, errOut.String())
	}
	if code := validateProgram(writeProgramDir(t, cliSpec, ""), &out, &errOut); code != 1 || !strings.Contains(errOut.String(), "gaps.sql") {
		t.Fatalf("code %d, stderr %q", code, errOut.String())
	}
}

func serveProgramAPI(t *testing.T, status int, body any) (api *client.API, seen *gen.ProgramSubmission) {
	t.Helper()
	seen = &gen.ProgramSubmission{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(seen)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	}))
	t.Cleanup(srv.Close)
	api, err := client.NewAPI(srv.Client(), srv.URL, "token")
	if err != nil {
		t.Fatal(err)
	}
	return api, seen
}

func TestCreateProgramPrintsTheVersion(t *testing.T) {
	created := gen.ProgramCreated{Id: "catalog-fill", Version: 3, Hash: "sha256:1", Warnings: []gen.ProgramIssue{{Path: "actions[0].kind", Message: "no executor"}}}
	for status, want := range map[int]string{201: "created catalog-fill version 3\n", 200: "unchanged catalog-fill version 3\n"} {
		api, seen := serveProgramAPI(t, status, created)
		var out, errOut bytes.Buffer
		dir := writeProgramDir(t, cliSpec, "SELECT 1 FROM {{dataset}}")
		if code := createProgram(context.Background(), api, dir, &out, &errOut); code != 0 || out.String() != want {
			t.Fatalf("code %d, out %q", code, out.String())
		}
		if seen.SpecYaml != cliSpec || seen.GapsSql != "SELECT 1 FROM {{dataset}}" || !strings.Contains(errOut.String(), "warning actions[0].kind: no executor") {
			t.Fatalf("sent %+v, stderr %q", seen, errOut.String())
		}
	}
}

func TestCreateProgramPrintsProblems(t *testing.T) {
	problems := gen.Error{Code: "invalid_program", Message: "1 problem", Details: []any{map[string]string{"path": "subject", "message": "is not a column of dataset online_retail"}}}
	api, _ := serveProgramAPI(t, http.StatusBadRequest, problems)
	var out, errOut bytes.Buffer
	if code := createProgram(context.Background(), api, writeProgramDir(t, cliSpec, "SELECT 1"), &out, &errOut); code != 1 || out.String() != "subject: is not a column of dataset online_retail\n" {
		t.Fatalf("code %d, out %q", code, out.String())
	}
	conflict, _ := serveProgramAPI(t, http.StatusConflict, gen.Error{Code: "schema_not_confirmed", Message: "no schema"})
	if code := createProgram(context.Background(), conflict, writeProgramDir(t, cliSpec, "SELECT 1"), &out, &errOut); code != 1 || !strings.Contains(errOut.String(), "schema_not_confirmed") {
		t.Fatalf("code %d, stderr %q", code, errOut.String())
	}
	if code := createProgram(context.Background(), conflict, t.TempDir(), &out, &errOut); code != 1 {
		t.Fatalf("code %d", code)
	}
}

func TestRunProgramChecksArguments(t *testing.T) {
	for _, args := range [][]string{{"program"}, {"program", "delete", "x"}, {"program", "create", "x", "--stage", "Bad"}, {"program", "create", "--stage", "dev"}} {
		if code := run(context.Background(), args); code != 2 {
			t.Fatalf("%v: code %d", args, code)
		}
	}
	if code := run(context.Background(), []string{"program", "validate", t.TempDir()}); code != 1 {
		t.Fatalf("validate of an empty folder: code %d", code)
	}
}
