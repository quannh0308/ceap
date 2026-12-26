package api

import (
	"slices"
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/models/brain"
	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/pipeline"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

func shipmentsFamily() home.Family {
	t := business.Table{Dataset: "parcel_shipments", Version: 1, Rows: 900, Key: []string{"shipment_id"}, Time: "shipped_at",
		Columns: []dataset.ColumnProfile{{Name: "shipment_id"}, {Name: "shipped_at"}, {Name: "weight_kg"}, {Name: "late"}}}
	return home.Family{ID: "parcel_shipments", Members: []home.Member{{Table: t}}, Nouns: map[string]string{"parcel_shipments": "parcel shipment"},
		Labels: []business.Label{{Dataset: "parcel_shipments", Column: "late"}}}
}

func TestALabelOnATableWhoseKeyNamesNoEntitySavesAsTheTablesRows(t *testing.T) {
	f := shipmentsFamily()
	facts := factsOf(f)
	if !slices.Equal(facts.Units[mr.UnitRow], []string{"shipment_id"}) {
		t.Fatalf("row unit %v", facts.Units)
	}
	r := mr.FromBrainSpec(brain.LabelSpec(f, f.Labels[0]))
	if r.Unit.Kind != mr.UnitRow {
		t.Fatalf("unit %+v", r.Unit)
	}
	for _, p := range mr.Check(r, facts) {
		if strings.HasPrefix(p.Field, "unit") {
			t.Errorf("the save check refuses the row unit: %+v", p)
		}
	}
	if w := mr.UnitMismatch(r, facts.Units); w != "" {
		t.Errorf("a row unit on shipment_id reads right: %q", w)
	}
	stored := r
	stored.Unit.Kind = mr.UnitCustomer
	if w := mr.UnitMismatch(stored, facts.Units); !strings.Contains(w, "names no customer") {
		t.Errorf("the old customer kind is caught: %q", w)
	}
}

func trainFlow(runID, service string) gen.Flow {
	step := "step:" + mr.BlockTrain
	return gen.Flow{Id: pipeline.RecipeFlowID(mr.FlowTrain, "rec"), Kind: "recipe-train", Title: "Late parcels: learn",
		LastRun: &gen.FlowRun{RunId: runID}, Diagram: &gen.FlowDiagram{Nodes: []gen.FlowDiagramNode{{Id: step, Name: "Train the model", Role: gen.FlowDiagramNodeRoleStep, Service: &service}}}}
}

func TestTheEngineerCheckFlagsATrainStepDrawnOnAnotherEngine(t *testing.T) {
	recipes := []pipeline.RecipeFlow{{ID: "rec", Trained: pipeline.Trained{RunID: "r1", Backend: mr.BackendSageMaker}}}
	f := trainFlow("r1", "glue")
	if hits := trainEngineHits(&f, recipes); len(hits) != 1 || !strings.Contains(hits[0], "on glue, but its newest run trained on sagemaker") {
		t.Fatalf("hits %v", hits)
	}
	for _, ok := range []gen.Flow{trainFlow("r1", "sagemaker"), trainFlow("r0", "glue")} {
		if hits := trainEngineHits(&ok, recipes); len(hits) != 0 {
			t.Errorf("no hit expected: %v", hits)
		}
	}
	glue := []pipeline.RecipeFlow{{ID: "rec", Trained: pipeline.Trained{RunID: "r1", Backend: mr.BackendGlue}}}
	if f := trainFlow("r1", "glue"); len(trainEngineHits(&f, glue)) != 0 {
		t.Error("a Glue run drawn on Glue reads right")
	}
}
