package modelrecipe

import "encoding/json"

const (
	ScheduleWeekly       = "weekly MON 03:00"
	ScheduleOnNewVersion = "on_new_version"
)

// WithDefaultSchedules fills an empty train schedule by kind: a model recipe learns weekly, a finder recipe
// (forecast, segment) on each new data version. A schedule the recipe names, such as none for practice, stays.
func WithDefaultSchedules(r Recipe) Recipe {
	t, err := Settings[TrainSettings](r.Block(BlockTrain))
	if err != nil || t.Schedule != "" {
		return r
	}
	t.Schedule = ScheduleWeekly
	if r.Purpose == PurposeForecast || r.Purpose == PurposeSegment {
		t.Schedule = ScheduleOnNewVersion
	}
	b := r.Block(BlockTrain)
	if b.Source == "" {
		b = Block{Source: SourceDefault, Version: 1}
	}
	raw, _ := json.Marshal(t)
	b.Settings = raw
	blocks := map[string]Block{}
	for k, v := range r.Blocks {
		blocks[k] = v
	}
	blocks[BlockTrain] = b
	r.Blocks = blocks
	return r
}
