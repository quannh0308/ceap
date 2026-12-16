package main

import (
	"os"
	"strings"
	"testing"
)

const sampleSpec = `
paths:
  /things/{id}:
    parameters:
      - name: id
        in: path
        required: true
        schema: {type: string}
    get:
      operationId: getThing
      x-ceap-right: read
      x-ceap-object: dataset:path.id
    put:
      operationId: putThing
      x-ceap-right: build
      x-ceap-object: dataset:path.id
      x-ceap-also: dataset:body.other:use
      requestBody:
        content:
          application/json:
            schema: {$ref: "#/components/schemas/Thing"}
  /things:
    post:
      operationId: postThing
      x-ceap-right: build
      x-ceap-object: dataset:body.id
      requestBody:
        content:
          application/json:
            schema: {$ref: "#/components/schemas/Thing"}
  /answer:
    get:
      operationId: getAnswerPage
      security: []
      x-ceap-right: none
      x-ceap-object: public
components:
  schemas:
    Thing:
      type: object
      required: [id, other]
      properties:
        id: {type: string}
        other: {type: string}
        note: {type: string}
        unit: {type: string}
`

func load(t *testing.T, spec string) ([]Operation, error) {
	t.Helper()
	return LoadOperations([]byte(spec))
}

func TestSampleSpecRendersEveryOperation(t *testing.T) {
	ops, err := load(t, sampleSpec)
	if err != nil {
		t.Fatal(err)
	}
	table, guard, err := Render(ops)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`{Operation: "getThing", Right: "read", Object: "dataset:path.id"}`, `"PutThing"`, `"PostThing"`, `"GetAnswerPage"`} {
		if !strings.Contains(string(table), want) {
			t.Errorf("table misses %s:\n%s", want, table)
		}
	}
	for _, want := range []string{
		`Ref{Kind: "dataset", Right: "read", ID: string(req.Id), Field: "id"}`,
		`Ref{Kind: "dataset", Right: "use", ID: text(req.Body, func(b *gen.PutThingJSONRequestBody) string { return string(b.Other) }), Field: "other"}`,
		`Form: FormCreate, Unit: text(req.Body, func(b *gen.PostThingJSONRequestBody) string { return deref(b.Unit) })`,
		"g.own(c, \"\")",
		"return g.inner.GetAnswerPage(ctx, req)",
	} {
		if !strings.Contains(string(guard), want) {
			t.Errorf("guard misses %s:\n%s", want, guard)
		}
	}
}

func TestDeclarationProblemsFailTheGenerator(t *testing.T) {
	cases := map[string]struct{ from, to, want string }{
		"no row":            {"      x-ceap-right: read\n      x-ceap-object: dataset:path.id\n", "", "getThing has no x-ceap-right or x-ceap-object"},
		"unknown right":     {"x-ceap-right: read\n", "x-ceap-right: peek\n", `unknown right "peek"`},
		"missing parameter": {"x-ceap-object: dataset:path.id\n    put", "x-ceap-object: dataset:path.name\n    put", "names path parameter name"},
		"optional field":    {"x-ceap-also: dataset:body.other:use", "x-ceap-also: dataset:body.note:use", "property note must be required"},
		"unknown kind":      {"x-ceap-object: dataset:body.id", "x-ceap-object: widget:body.id", `object "widget:body.id"`},
		"another public":    {"x-ceap-right: read\n      x-ceap-object: dataset:path.id\n    put", "x-ceap-right: none\n      x-ceap-object: public\n      security: []\n    put", "getThing is declared public"},
		"open without decl": {"      x-ceap-right: none\n      x-ceap-object: public\n", "      x-ceap-right: read\n      x-ceap-object: signed_in\n", "public and security [] must go together"},
	}
	for name, c := range cases {
		spec := strings.Replace(sampleSpec, c.from, c.to, 1)
		if spec == sampleSpec {
			t.Fatalf("%s: the replacement did not apply", name)
		}
		_, err := load(t, spec)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want %q", name, err, c.want)
		}
	}
}

func TestTheRealSpecDeclaresEveryOperation(t *testing.T) {
	spec, err := os.ReadFile("../../../../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	ops, err := LoadOperations(spec)
	if err != nil {
		t.Fatal(err)
	}
	if want := strings.Count(string(spec), "operationId:"); len(ops) != want {
		t.Fatalf("declared %d operations, the spec has %d", len(ops), want)
	}
	var public []string
	for _, op := range ops {
		if op.Public {
			public = append(public, op.ID)
		}
	}
	if strings.Join(public, ",") != "getAnswerPage,postResults" {
		t.Errorf("public operations: %v", public)
	}
}

func TestAnyKindReadsTheKindFromThePath(t *testing.T) {
	spec := strings.Replace(sampleSpec, "  /answer:", `  /objects/{kind}/{id}/move:
    parameters:
      - {name: kind, in: path, required: true, schema: {type: string}}
      - {name: id, in: path, required: true, schema: {type: string}}
    post:
      operationId: moveThing
      x-ceap-right: administer
      x-ceap-object: any:path.id
  /answer:`, 1)
	ops, err := load(t, spec)
	if err != nil {
		t.Fatal(err)
	}
	_, guard, err := Render(ops)
	if err != nil {
		t.Fatal(err)
	}
	if want := `Ref{Kind: string(req.Kind), Right: "administer", ID: string(req.Id), Field: "id"}`; !strings.Contains(string(guard), want) {
		t.Fatalf("guard misses %s", want)
	}
	if _, err := load(t, strings.Replace(spec, "x-ceap-object: any:path.id", "x-ceap-object: any:body.id", 1)); err == nil {
		t.Fatal("any needs the id from the path")
	}
}

func TestPathCreateMakesANewObjectFromThePathID(t *testing.T) {
	spec := strings.Replace(sampleSpec, "      x-ceap-right: build\n      x-ceap-object: dataset:path.id\n      x-ceap-also", "      x-ceap-right: build\n      x-ceap-object: dataset:path.id:create\n      x-ceap-also", 1)
	ops, err := load(t, spec)
	if err != nil {
		t.Fatal(err)
	}
	for _, op := range ops {
		if op.ID == "putThing" && (op.Refs[0].Form != "FormCreate" || op.Owns != "created" || op.Refs[0].Unit == "") {
			t.Fatalf("op %+v", op)
		}
	}
	bad := strings.Replace(spec, "x-ceap-right: build\n      x-ceap-object: dataset:path.id:create", "x-ceap-right: read\n      x-ceap-object: dataset:path.id:create", 1)
	if _, err := load(t, bad); err == nil || !strings.Contains(err.Error(), ":create needs") {
		t.Fatalf("err %v", err)
	}
}
