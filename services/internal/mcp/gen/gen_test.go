package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

const sampleSpec = `
paths:
  /things/{id}:
    parameters:
      - $ref: "#/components/parameters/ThingId"
    get:
      operationId: getThing
      summary: Read a thing
      x-mcp-tool: read_thing
      x-mcp-access: read
      parameters:
        - name: include
          in: query
          schema: {type: string}
    post:
      operationId: postThing
      summary: Change a thing
  /things/{id}/draft:
    parameters:
      - name: id
        in: path
        required: true
        schema: {type: string}
    post:
      operationId: postThingDraft
      summary: Draft a thing
      x-mcp-tool: draft_thing
      x-mcp-access: read
      requestBody:
        required: true
        content:
          application/json:
            schema:
              $ref: "#/components/schemas/Draft"
components:
  parameters:
    ThingId:
      name: id
      in: path
      required: true
      schema: {type: string}
  schemas:
    Draft:
      type: object
      properties:
        part: {$ref: "#/components/schemas/Part"}
    Part:
      type: string
`

func TestLoadTaggedOperationsReadsOnlyTaggedOperations(t *testing.T) {
	ops, err := LoadTaggedOperations([]byte(sampleSpec))
	if err != nil {
		t.Fatal(err)
	}
	if len(ops) != 2 || ops[0].Tool != "draft_thing" || ops[1].Tool != "read_thing" {
		t.Fatalf("ops = %+v", ops)
	}
	read := ops[1]
	if read.OperationID != "GetThing" || read.PathParams[0].GoType != "gen.ThingId" || read.QueryParams[0].Name != "include" {
		t.Fatalf("read = %+v", read)
	}
	draft := ops[0]
	if !draft.BodyRequired || draft.Defs["Part"] == nil || draft.Defs["Draft"] == nil || draft.PathParams[0].GoType != "string" {
		t.Fatalf("draft = %+v", draft)
	}
}

func TestLoadTaggedOperationsRejectsBadSpecs(t *testing.T) {
	cases := map[string]string{
		"not yaml":        "paths: [",
		"unknown ref":     "paths:\n  /a:\n    get:\n      operationId: a\n      x-mcp-tool: a\n      parameters:\n        - $ref: '#/components/parameters/Nope'\n",
		"nameless param":  "paths:\n  /a:\n    get:\n      operationId: a\n      x-mcp-tool: a\n      parameters:\n        - in: query\n",
		"tool not string": "paths:\n  /a:\n    get:\n      operationId: a\n      x-mcp-tool: 3\n",
		"no operation id": "paths:\n  /a:\n    get:\n      x-mcp-tool: a\n",
	}
	for name, spec := range cases {
		if _, err := LoadTaggedOperations([]byte(spec)); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func TestCheckOperationsFindsEachProblem(t *testing.T) {
	cases := []struct {
		name string
		ops  []Operation
		want string
	}{
		{"duplicate", []Operation{{Tool: "a", Access: "read", OperationID: "One"}, {Tool: "a", Access: "read", OperationID: "Two"}}, "One and Two"},
		{"missing access", []Operation{{Tool: "a", OperationID: "One"}}, "without x-mcp-access: read"},
		{"write access", []Operation{{Tool: "a", Access: "write", OperationID: "One"}}, `x-mcp-access "write"`},
	}
	for _, c := range cases {
		err := CheckOperations(c.ops)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: error = %v", c.name, err)
		}
	}
	if err := CheckOperations([]Operation{{Tool: "a", Access: "read"}, {Tool: "b", Access: "read"}}); err != nil {
		t.Fatal(err)
	}
}

func TestCheckFailsForAnyTaggedOperationWithoutReadAccess(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		ops := rapid.SliceOfN(rapid.Custom(func(t *rapid.T) Operation {
			return Operation{Tool: rapid.StringMatching(`[a-z]{1,8}`).Draw(t, "tool"), Access: "read", OperationID: "Op"}
		}), 0, 6).Draw(t, "ops")
		bad := Operation{Tool: "zz_bad", OperationID: "Bad", Access: rapid.StringMatching(`|write|admin|READ|[a-z]{1,6}`).Filter(func(s string) bool { return s != "read" }).Draw(t, "access")}
		at := rapid.IntRange(0, len(ops)).Draw(t, "at")
		ops = append(ops[:at], append([]Operation{bad}, ops[at:]...)...)
		if CheckOperations(ops) == nil {
			t.Fatalf("no error for %+v", ops)
		}
	})
}

func TestRenderToolsEmitsOneToolPerOperation(t *testing.T) {
	ops, err := LoadTaggedOperations([]byte(sampleSpec))
	if err != nil {
		t.Fatal(err)
	}
	src, err := RenderTools(ops)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`Name:        "read_thing"`, `Query gen.GetThingParams`, `Body *gen.PostThingDraftJSONRequestBody`, `"$defs"`, `#/$defs/Part`} {
		if !strings.Contains(string(src), want) {
			t.Errorf("missing %s in\n%s", want, src)
		}
	}
	if _, err := RenderTools([]Operation{{Tool: "x", OperationID: "X", Summary: "a", Body: map[string]any{"description": "`"}}}); err == nil {
		t.Fatal("expected an error for a backtick")
	}
}

func TestGenerateToolsWritesTheFileOrFails(t *testing.T) {
	dir := t.TempDir()
	spec := filepath.Join(dir, "spec.yaml")
	if err := os.WriteFile(spec, []byte(sampleSpec), 0o600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "tools_gen.go")
	if err := generateTools(spec, out); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(out); err != nil {
		t.Fatal(err)
	}
	bad := strings.Replace(sampleSpec, "x-mcp-access: read\n      requestBody", "requestBody", 1)
	if err := os.WriteFile(spec, []byte(bad), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := generateTools(spec, out); err == nil {
		t.Fatal("expected a check error")
	}
	if err := generateTools(filepath.Join(dir, "missing.yaml"), out); err == nil {
		t.Fatal("expected a read error")
	}
}
