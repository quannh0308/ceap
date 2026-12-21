package modelrecipe_test

import (
	"encoding/json"
	"testing"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
)

func trainSchedule(t *testing.T, r mr.Recipe) string {
	t.Helper()
	s, err := mr.Settings[mr.TrainSettings](r.Block(mr.BlockTrain))
	if err != nil {
		t.Fatal(err)
	}
	return s.Schedule
}

func TestDefaultSchedulesByKind(t *testing.T) {
	model := mr.Recipe{Purpose: mr.PurposeClassify, Blocks: map[string]mr.Block{}}
	if got := trainSchedule(t, mr.WithDefaultSchedules(model)); got != mr.ScheduleWeekly {
		t.Fatalf("a model recipe learns weekly, got %q", got)
	}
	if len(model.Blocks) != 0 {
		t.Fatal("the input recipe is not changed")
	}
	finder := mr.Recipe{Purpose: mr.PurposeSegment, Blocks: map[string]mr.Block{mr.BlockTrain: {Source: mr.SourceDefault, Version: 2, Settings: json.RawMessage(`{"model":"m"}`)}}}
	got := mr.WithDefaultSchedules(finder)
	if trainSchedule(t, got) != mr.ScheduleOnNewVersion || got.Block(mr.BlockTrain).Version != 2 {
		t.Fatalf("a finder recipe learns on each new version: %+v", got.Block(mr.BlockTrain))
	}
	practice := mr.Recipe{Purpose: mr.PurposeForecast, Blocks: map[string]mr.Block{mr.BlockTrain: {Source: mr.SourceDefault, Version: 1, Settings: json.RawMessage(`{"schedule":"none"}`)}}}
	if trainSchedule(t, mr.WithDefaultSchedules(practice)) != "none" {
		t.Fatal("a named schedule stays")
	}
}
