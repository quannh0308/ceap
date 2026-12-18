package pipeline

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"
)

const bindingsFile = "testdata/bindings.json"

type bindingsDoc struct {
	Machines map[string]machineBinding `json:"machines"`
	Names    map[string][]string       `json:"names"`
	Program  string                    `json:"programSchedule"`
}

type machineBinding struct {
	Bound  []string `json:"bound"`
	Hidden []string `json:"hidden"`
}

func renderBindings(t *testing.T) []byte {
	bound, hidden := BoundStates()
	doc := bindingsDoc{Machines: map[string]machineBinding{}, Names: BoundNames(), Program: ProgramScheduleSuffix("{stage}", "{program}")}
	for m := range bound {
		doc.Machines[m] = machineBinding{Bound: bound[m], Hidden: append([]string{}, hidden[m]...)}
	}
	for m := range hidden {
		if _, ok := doc.Machines[m]; !ok {
			doc.Machines[m] = machineBinding{Bound: []string{}, Hidden: hidden[m]}
		}
	}
	body, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return append(body, '\n')
}

func TestTheBindingsFileMatchesTheTemplates(t *testing.T) {
	want := renderBindings(t)
	if os.Getenv("CEAP_UPDATE_BINDINGS") == "1" {
		if err := os.WriteFile(bindingsFile, want, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(bindingsFile)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("%s is stale: run CEAP_UPDATE_BINDINGS=1 go test ./internal/models/pipeline/ -run TestTheBindingsFileMatchesTheTemplates", bindingsFile)
	}
}

func TestNoStateIsBothBoundAndHidden(t *testing.T) {
	bound, hidden := BoundStates()
	for m, states := range hidden {
		for _, s := range states {
			for _, b := range bound[m] {
				if b == s {
					t.Errorf("%s %s is bound and hidden", m, s)
				}
			}
		}
	}
}

func TestProgramSchedulesUseTheSchedulerNameHelper(t *testing.T) {
	if got := ProgramScheduleSuffix("dev", "weekly-review"); got != "program-weekly-review" {
		t.Fatalf("suffix %q", got)
	}
}
