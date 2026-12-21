package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/quannh0308/ceap/services/internal/act/chooser"
	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/models/brain"
	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/recipetest"
)

const testdata = "../../internal/models/modelrecipe/testdata"

func files(t *testing.T, glob string) [][]byte {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(testdata, glob))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no testdata for %s: %v", glob, err)
	}
	out := make([][]byte, 0, len(paths))
	for _, p := range paths {
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, raw)
	}
	return out
}

func everyEntry(t *testing.T) []Entry {
	t.Helper()
	var out []Entry
	for _, raw := range files(t, "specs/*.json") {
		var s brain.Spec
		if err := json.Unmarshal(raw, &s); err != nil {
			t.Fatal(err)
		}
		out = append(out, ColumnEntry(s, &Champion{Version: 1, URI: "s3://b/models/x/run/trees.json", Passed: true, Champion: true}, false))
	}
	for _, raw := range files(t, "plans/*.json") {
		var p brain.Plan
		if err := json.Unmarshal(raw, &p); err != nil {
			t.Fatal(err)
		}
		for i := range p.Outcomes {
			out = append(out, PlanEntry(p, p.Outcomes[i], nil))
		}
	}
	for _, raw := range files(t, "programs/*.yaml") {
		b, problems := program.ParseBundle(raw, nil)
		if len(problems) > 0 {
			t.Fatalf("parse a program: %v", problems)
		}
		out = append(out, ProgramEntry(b.Spec, nil))
	}
	for _, f := range []string{"forecast", "segments", "anomalies", "changes"} {
		out = append(out, FinderEntry(FinderRun{Dataset: "nyc_yellow", Finder: f, Version: 2, RunID: "r1", State: "succeeded", SK: "VERSION#000002#" + f}))
	}
	return out
}

func TestEveryShapeCompilesBackToItsSource(t *testing.T) {
	shapes := map[string]int{}
	entries := everyEntry(t)
	for i := range entries {
		e := entries[i]
		shapes[e.Shape]++
		if err := CompileBack(&e); err != nil {
			t.Error(err)
		}
		if len(mr.Words(e.Recipe)) == 0 {
			t.Errorf("%s reads as no sentence", e.RecipeID)
		}
	}
	if shapes[ShapeColumn] == 0 || shapes[ShapePlan] == 0 || shapes[ShapeProgram] == 0 || shapes[ShapeFinder] != 4 {
		t.Fatalf("shapes covered: %v", shapes)
	}
}

func TestCompileBackFindsAChangedSource(t *testing.T) {
	e := everyEntry(t)[0]
	s := e.source.(brain.Spec)
	s.HorizonDays++
	e.source = s
	if CompileBack(&e) == nil {
		t.Fatal("a recipe that no longer matches its source passed")
	}
}

func champion(version string) map[string]types.AttributeValue {
	return map[string]types.AttributeValue{"pk": &types.AttributeValueMemberS{Value: "MODEL#review-writer@olist_orders"},
		"sk": &types.AttributeValueMemberS{Value: "CHAMPION"}, "version": &types.AttributeValueMemberN{Value: version}, "ruleVersion": &types.AttributeValueMemberN{Value: "2"}}
}

func planEntry(t *testing.T) (Entry, *recipetest.DB, *Migrator) {
	t.Helper()
	var p brain.Plan
	if err := json.Unmarshal(files(t, "plans/olist.json")[0], &p); err != nil {
		t.Fatal(err)
	}
	var o brain.Outcome
	for i := range p.Outcomes {
		if p.Outcomes[i].Name == brain.ReviewText {
			o = p.Outcomes[i]
		}
	}
	p.Dataset = "olist_orders"
	e := PlanEntry(p, o, &Champion{Ref: "review-writer@olist_orders", Version: 3, URI: "s3://b/models/rw/3/model.json", Passed: true, Champion: true})
	db := recipetest.NewDB()
	e.OldItem = champion("3")
	db.Items[recipetest.ID(e.OldItem)] = champion("3")
	objects := &recipetest.S3{Objects: map[string]string{}}
	store := mr.NewStore(db, objects, "t", "b")
	store.Now = func() time.Time { return time.Date(2026, 12, 21, 18, 0, 0, 0, time.UTC) }
	return e, db, &Migrator{Store: store, DB: db, Objects: objects, Table: "t", Bucket: "b"}
}

func TestMigrateKeepsTheChampionAndASecondRunWritesNothing(t *testing.T) {
	e, db, m := planEntry(t)
	ctx := context.Background()
	first, err := m.Migrate(ctx, &e)
	if err != nil || first.Step != StepWritten || first.Writes == 0 {
		t.Fatalf("first run: %+v %v", first, err)
	}
	live, err := m.Store.GetLive(ctx, e.RecipeID)
	if err != nil || live.RecipeVersion != 1 || live.Champion.Version != 3 || live.Champion.Ref != "review-writer@olist_orders" {
		t.Fatalf("live pointer: %+v %v", live, err)
	}
	copyItem := db.Items[recipetest.ID(e.OldItem)]
	if recipetest.Str(copyItem["version"]) != "3" || recipetest.Str(copyItem["ruleVersion"]) != "2" || copyItem["recipeCopy"] == nil {
		t.Fatalf("the champion item is not a read copy of the same version: %v", copyItem)
	}
	before := len(db.Items)
	second, err := m.Migrate(ctx, &e)
	if err != nil || second.Step != StepUnchanged || second.Writes != 0 || len(db.Items) != before {
		t.Fatalf("second run: %+v %v, items %d to %d", second, err, before, len(db.Items))
	}
}

func TestMigrateRefusesARecipeIDThatSomeoneElseMade(t *testing.T) {
	e, _, m := planEntry(t)
	ctx := context.Background()
	other := e.Recipe
	other.Title = "made by a person"
	if err := m.Store.PutVersion(ctx, other, mr.Version{Version: 1, MadeBy: "a person", MadeHow: "person"}); err != nil {
		t.Fatal(err)
	}
	res, err := m.Migrate(ctx, &e)
	if err != nil || res.Step != StepConflict || res.Writes != 0 {
		t.Fatalf("got %+v %v", res, err)
	}
}

func TestRevertPutsBackTheOldChampionItemAndRemovesTheRecipe(t *testing.T) {
	e, db, m := planEntry(t)
	ctx := context.Background()
	if _, err := m.Migrate(ctx, &e); err != nil {
		t.Fatal(err)
	}
	res, err := m.Revert(ctx, &e)
	if err != nil || res.Step != StepReverted {
		t.Fatalf("revert: %+v %v", res, err)
	}
	got := db.Items[recipetest.ID(e.OldItem)]
	if want, _ := itemJSON(champion("3")); string(mustJSON(t, got)) != string(want) {
		t.Fatalf("champion item after revert: %s", mustJSON(t, got))
	}
	for k := range db.Items {
		if hasPrefix(k, "RECIPE#"+e.RecipeID+"|") || k == "RECIPES#olist_orders|RECIPE#"+e.RecipeID {
			t.Fatalf("left after revert: %s", k)
		}
	}
	again, err := m.Migrate(ctx, &e)
	if err != nil || again.Step != StepWritten {
		t.Fatalf("migrate after revert: %+v %v", again, err)
	}
}

func TestRevertRefusesARecipeUsedSinceTheMigration(t *testing.T) {
	e, db, m := planEntry(t)
	ctx := context.Background()
	if _, err := m.Migrate(ctx, &e); err != nil {
		t.Fatal(err)
	}
	run := map[string]types.AttributeValue{"pk": &types.AttributeValueMemberS{Value: "RECIPE#" + e.RecipeID}, "sk": &types.AttributeValueMemberS{Value: "RUN#train#r1"}}
	db.Items[recipetest.ID(run)] = run
	res, err := m.Revert(ctx, &e)
	if err != nil || res.Step != StepRefused || res.Writes != 0 {
		t.Fatalf("got %+v %v", res, err)
	}
}

func mustJSON(t *testing.T, it map[string]types.AttributeValue) json.RawMessage {
	t.Helper()
	raw, err := itemJSON(it)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func at(s string) time.Time {
	v, _ := time.Parse(time.RFC3339, s)
	return v
}

func personProgram(t *testing.T) Entry {
	t.Helper()
	s := program.Spec{Program: "win-back", Title: "Win back", Dataset: "olist_orders", Subject: "customer_id", Holdout: 0.2,
		Actions: []program.Action{{Kind: "route"}}, Schedule: "none"}
	return ProgramEntry(s, nil)
}

func TestDryRunCountsWhatThePersonKeyWouldHaveDeferred(t *testing.T) {
	e := personProgram(t)
	now := at("2026-12-21T18:00:00Z")
	acts := []Action{
		{ProgramID: "mail", Kind: "ask", Channel: "email", Status: "executed", PersonKey: "p1", at: at("2026-12-20T08:00:00Z")},
		{ProgramID: "win-back", Kind: "route", Status: "executed", PersonKey: "p1", Arm: "treated", at: at("2026-12-20T09:00:00Z")},
		{ProgramID: "win-back", Kind: "route", Status: "failed", Subject: "p2", Arm: "treated", at: at("2026-12-20T09:00:00Z")},
		{ProgramID: "win-back", Kind: "route", Status: "executed", PersonKey: "p2", Arm: "treated", at: at("2026-12-20T10:00:00Z")},
		{ProgramID: "win-back", Kind: "route", Status: "executed", PersonKey: "p3", Arm: "holdout", at: at("2026-12-20T10:00:00Z")},
		{ProgramID: "win-back", Kind: "route", Status: "executed", PersonKey: "p1", Arm: "treated", at: at("2026-12-01T10:00:00Z")},
		{ProgramID: "gone", Kind: "hand_off", Status: "executed", PersonKey: "p1", at: at("2026-12-20T11:00:00Z")},
	}
	d := RunDryRun(acts, []Entry{e}, now)
	if d.Read != 6 || d.Scoped != 3 || d.Deferred != 2 || d.ByProgram["win-back"] != 2 {
		t.Fatalf("dry run: %+v", d)
	}
	if len(d.Unscoped.Programs) != 1 || d.Unscoped.Scoped != 1 || d.Unscoped.Deferred != 1 {
		t.Fatalf("programs not on the stage: %+v", d.Unscoped)
	}
}

func TestAMigratedProgramKeepsItsArms(t *testing.T) {
	e := personProgram(t)
	var acts []Action
	for _, s := range []string{"c1", "c2", "c3", "c4", "c5", "c6", "c7", "c8"} {
		acts = append(acts, Action{ProgramID: "win-back", Subject: s, Arm: string(chooser.AssignArm("win-back", s, 0.2))})
	}
	got := CheckArms(acts, []Entry{e})
	if len(got) != 1 || got[0].Actions != 8 || got[0].Same != 8 {
		t.Fatalf("arms: %+v", got)
	}
	if e.Recipe.Arms.Kind != mr.ArmsProgram || e.Recipe.Arms.Program != "win-back" {
		t.Fatalf("arms kind: %+v", e.Recipe.Arms)
	}
}

func TestFinderRecipesRunOnNewDataWithNoScoreOrSelect(t *testing.T) {
	e := FinderEntry(FinderRun{Dataset: "fin_trans", Finder: "anomalies", Version: 2, SK: "VERSION#000002#anomalies#r"})
	if _, ok := e.Recipe.Blocks[mr.BlockScore]; ok {
		t.Fatal("a finder recipe has a score block")
	}
	if _, ok := e.Recipe.Blocks[mr.BlockSelect]; ok {
		t.Fatal("a finder recipe has a select block")
	}
	spec, err := FinderOf(e.Recipe)
	if err != nil || spec.Schedule != mr.ScheduleOnNewVersion || e.Recipe.Unit.Kind != UnitDataset {
		t.Fatalf("finder: %+v %v %+v", spec, err, e.Recipe.Unit)
	}
}
