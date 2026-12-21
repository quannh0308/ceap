package api

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/recipetest"
	"github.com/quannh0308/ceap/services/internal/platform/config"
)

func TestLastSlotReadsEveryScheduleShape(t *testing.T) {
	now := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	for schedule, want := range map[string]string{
		"daily 09:30": "2026-12-23T09:30", "daily 11:00": "2026-12-22T11:00", "weekly MON 03:00": "2026-12-21T03:00",
		"weekly WED 10:00": "2026-12-23T10:00", "monthly 5 03:00": "2026-12-05T03:00", "monthly 28 03:00": "2026-11-28T03:00",
	} {
		got, ok := LastSlot(schedule, now)
		if !ok || got.Format("2006-01-02T15:04") != want {
			t.Errorf("%s: %v %v", schedule, got, ok)
		}
	}
	for _, s := range []string{"none", "on_new_version", "", "weekly XYZ 03:00"} {
		if _, ok := LastSlot(s, now); ok {
			t.Errorf("%q has a slot", s)
		}
	}
	long := ScheduledRunID(strings.Repeat("a", 80), mr.FlowTrain, "20261221T0300")
	if len(long) != 80 || long == ScheduledRunID(strings.Repeat("a", 79)+"b", mr.FlowTrain, "20261221T0300") {
		t.Fatal(long)
	}
}

func scheduleRig(t *testing.T) (recipeRig, *recipetest.DB) {
	t.Helper()
	h := newHomeFixture()
	db, objects := recipetest.NewDB(), &recipetest.S3{}
	store := mr.NewStore(db, objects, "state", "artifacts")
	flows := &recordingFlows{}
	h.deps.Recipes = RecipeDeps{Store: store, Flows: flows, Outputs: objectOutputs{s3: objects}}
	h.deps.NewID = func() string { return "01TEST" }
	g := recipeRig{s: NewServer(config.Config{}, h.deps), store: store, flows: flows, s3: objects}
	g.create(t)
	if err := store.PutModel(context.Background(), "shop-repeat", mr.Model{Version: 1, RecipeVersion: 1, Passed: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Move(context.Background(), mr.MoveRequest{RecipeID: "shop-repeat", Kind: mr.MoveAccept, To: mr.Pointer{RecipeVersion: 1, ModelVersion: 1}, By: "you"}); err != nil {
		t.Fatal(err)
	}
	return g, db
}

func TestAWeeklyTrainScheduleStartsOneScheduledRunInItsHour(t *testing.T) {
	g, _ := scheduleRig(t)
	ctx := context.Background()
	d := g.s.deps.Recipes
	monday := time.Date(2026, 12, 28, 3, 10, 0, 0, time.UTC)
	got, err := g.s.tickRecipe(ctx, d, "shop-repeat", monday)
	if err != nil || len(got) != 1 {
		t.Fatalf("%+v %v", got, err)
	}
	in := got[0]
	if in.Flow != mr.FlowTrain || in.Trigger != mr.TriggerSchedule || in.RecipeVersion != 1 || in.ModelVersion != 1 || in.RunID != "s-train-20261228T0300-shop-repeat" {
		t.Fatalf("%+v", in)
	}
	again, _ := g.s.tickRecipe(ctx, d, "shop-repeat", monday.Add(30*time.Minute))
	if len(again) != 1 || again[0].RunID != in.RunID {
		t.Fatalf("a second tick in the hour names the same run: %+v", again)
	}
	for _, at := range []time.Time{monday.Add(time.Hour), monday.AddDate(0, 0, 1)} {
		if late, _ := g.s.tickRecipe(ctx, d, "shop-repeat", at); len(late) != 0 {
			t.Fatalf("%v: %+v", at, late)
		}
	}
	for range mr.FailsToPause {
		if _, err := g.store.CountFailure(ctx, "shop-repeat", mr.FlowTrain); err != nil {
			t.Fatal(err)
		}
	}
	if paused, _ := g.s.tickRecipe(ctx, d, "shop-repeat", monday); len(paused) != 0 {
		t.Fatalf("a paused schedule started: %+v", paused)
	}
}

func TestOnNewVersionStartsATrainRunWhenTheDataIsNewerThanTheLastTrainRead(t *testing.T) {
	g, db := scheduleRig(t)
	ctx := context.Background()
	d := g.s.deps.Recipes
	r, _, err := g.s.latestRecipe(ctx, d, "shop-repeat")
	if err != nil {
		t.Fatal(err)
	}
	r.Blocks[mr.BlockTrain] = mr.Block{Source: mr.SourceDefault, Version: 1, Settings: []byte(`{"schedule":"on_new_version"}`)}
	putData := func(v string) {
		_, _ = db.PutItem(ctx, &dynamodb.PutItemInput{TableName: aws.String("state"), Item: map[string]types.AttributeValue{
			"pk": &types.AttributeValueMemberS{Value: "DATASET#shop_orders"}, "sk": &types.AttributeValueMemberS{Value: "VERSION#" + v}}})
	}
	putData("000003")
	if mark, err := newVersionMark(ctx, d, r); err != nil || mark != "" {
		t.Fatalf("a recipe that never trained waits for its first run by hand: %q %v", mark, err)
	}
	run := mr.FlowInput{RecipeID: "shop-repeat", Flow: mr.FlowTrain, RecipeVersion: 1, RunID: "r-1", Mode: mr.ModeRun}
	if _, err := g.store.StartRun(ctx, run, mr.Pointer{RecipeVersion: 1}); err != nil {
		t.Fatal(err)
	}
	if err := g.store.SetBlock(ctx, run, mr.BlockData, mr.BlockState{State: mr.RunPassed, OutputKey: "executions/r-1/data/output.json"}); err != nil {
		t.Fatal(err)
	}
	g.s3.Objects["executions/r-1/data/output.json"] = `{"data":{"dataVersion":3}}`
	if mark, _ := newVersionMark(ctx, d, r); mark != "" {
		t.Fatalf("the data the last run read: %q", mark)
	}
	putData("000004")
	if mark, err := newVersionMark(ctx, d, r); err != nil || mark != "v4" {
		t.Fatalf("a newer version: %q %v", mark, err)
	}
}
