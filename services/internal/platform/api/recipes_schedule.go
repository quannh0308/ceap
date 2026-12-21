package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	sfntypes "github.com/aws/aws-sdk-go-v2/service/sfn/types"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/platform/access"
)

// RecipeTickWindow is how long after its slot a time schedule still starts its flow: the tick runs every 15 minutes, so a
// late or failed tick is retried by the next ones, and the run id of the slot keeps it to one run.
const RecipeTickWindow = time.Hour

var weekdayOf = map[string]time.Weekday{"SUN": time.Sunday, "MON": time.Monday, "TUE": time.Tuesday, "WED": time.Wednesday,
	"THU": time.Thursday, "FRI": time.Friday, "SAT": time.Saturday}

// RecipeTickEvent is what the 15-minute recipe schedule sends to the API function.
type RecipeTickEvent struct {
	RecipeTick string `json:"recipeTick"`
}

// RecipeTicker is the API function's side of the recipe schedule.
type RecipeTicker interface {
	RecipeTick(ctx context.Context, now time.Time) ([]mr.FlowInput, error)
}

func routeRecipeTick(ctx context.Context, raw json.RawMessage, runs ScheduledRunner) (result any, handled bool, err error) {
	var e RecipeTickEvent
	ticker, ok := runs.(RecipeTicker)
	if !ok || json.Unmarshal(raw, &e) != nil || e.RecipeTick == "" {
		return nil, false, nil
	}
	started, err := ticker.RecipeTick(ctx, time.Now().UTC())
	return map[string]int{"started": len(started)}, true, err
}

// LastSlot is the latest time at or before now that a recipe schedule names; on_new_version and none have none.
func LastSlot(schedule string, now time.Time) (time.Time, bool) {
	now = now.UTC()
	parts := strings.Fields(schedule)
	if len(parts) < 2 {
		return time.Time{}, false
	}
	clock, err := time.Parse("15:04", parts[len(parts)-1])
	if err != nil {
		return time.Time{}, false
	}
	today := time.Date(now.Year(), now.Month(), now.Day(), clock.Hour(), clock.Minute(), 0, 0, time.UTC)
	switch {
	case parts[0] == "daily" && len(parts) == 2:
		return stepBack(today, now, func(time.Time) bool { return true }), true
	case parts[0] == "weekly" && len(parts) == 3:
		day, ok := weekdayOf[parts[1]]
		return stepBack(today, now, func(t time.Time) bool { return t.Weekday() == day }), ok
	case parts[0] == "monthly" && len(parts) == 3:
		d, err := strconv.Atoi(parts[1])
		slot := today.AddDate(0, 0, d-today.Day())
		if slot.After(now) {
			slot = slot.AddDate(0, -1, 0)
		}
		return slot, err == nil
	}
	return time.Time{}, false
}

func stepBack(slot, now time.Time, fits func(time.Time) bool) time.Time {
	for slot.After(now) || !fits(slot) {
		slot = slot.AddDate(0, 0, -1)
	}
	return slot
}

// ScheduledRunID names one scheduled run; the same slot or data version always gives the same id, and the state machine
// refuses a second execution of one name, so a schedule starts each slot once.
func ScheduledRunID(recipeID, flow, mark string) string {
	id := "s-" + flow + "-" + mark + "-" + recipeID
	if len(id) <= 80 {
		return id
	}
	sum := sha256.Sum256([]byte(id))
	return id[:71] + "-" + hex.EncodeToString(sum[:4])
}

// RecipeTick starts the train and score flows whose saved schedule is due: a time slot in the last hour, or for
// on_new_version a data version newer than the one the last train run read. Recipes with no live version, a paused
// schedule, or a finder purpose that no recipe block trains are left alone.
func (s *Server) RecipeTick(ctx context.Context, now time.Time) ([]mr.FlowInput, error) {
	d, err := s.recipes()
	if errors.Is(err, ErrRecipesOff) || s.deps.Catalog == nil {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	datasets, err := s.deps.Catalog.ListDatasets(ctx, access.ReachOf(ctx))
	if err != nil {
		return nil, err
	}
	var started []mr.FlowInput
	var errs []error
	for i := range datasets {
		rows, err := d.Store.List(ctx, datasets[i].ID)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		for _, row := range rows {
			got, err := s.tickRecipe(ctx, d, row.RecipeID, now)
			started = append(started, got...)
			if err != nil {
				slog.WarnContext(ctx, "recipe schedule did not start", "recipe", row.RecipeID, "error", err)
				errs = append(errs, err)
			}
		}
	}
	return started, errors.Join(errs...)
}

func (s *Server) tickRecipe(ctx context.Context, d RecipeDeps, recipeID string, now time.Time) ([]mr.FlowInput, error) {
	live, err := d.Store.GetLive(ctx, recipeID)
	if errors.Is(err, mr.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	v, err := d.Store.GetVersion(ctx, recipeID, live.RecipeVersion)
	if err != nil {
		return nil, err
	}
	r, err := v.Recipe()
	if err != nil {
		return nil, err
	}
	if slices.Contains(mr.Finders, r.Purpose) {
		return nil, nil
	}
	train, _ := mr.Settings[mr.TrainSettings](r.Block(mr.BlockTrain))
	score, _ := mr.Settings[mr.ScoreSettings](r.Block(mr.BlockScore))
	var out []mr.FlowInput
	var errs []error
	for flow, schedule := range map[string]string{mr.FlowTrain: train.Schedule, mr.FlowScore: score.Schedule} {
		in, started, err := s.startDue(ctx, d, r, live, flow, schedule, now)
		if started {
			out = append(out, in)
		}
		errs = append(errs, err)
	}
	return out, errors.Join(errs...)
}

// startDue starts one flow of a live recipe when its schedule is due and not paused; a slot that already ran is no error.
func (s *Server) startDue(ctx context.Context, d RecipeDeps, r mr.Recipe, live mr.Live, flow, schedule string, now time.Time) (mr.FlowInput, bool, error) {
	mark, err := s.dueMark(ctx, d, r, flow, schedule, now)
	if err != nil || mark == "" {
		return mr.FlowInput{}, false, err
	}
	if f, err := d.Store.GetFails(ctx, r.RecipeID, flow); err != nil || f.Paused {
		return mr.FlowInput{}, false, err
	}
	in := mr.FlowInput{RecipeID: r.RecipeID, Flow: flow, RecipeVersion: live.RecipeVersion, ModelVersion: live.Champion.Version,
		RunID: ScheduledRunID(r.RecipeID, flow, mark), RunDay: now.Format(time.DateOnly), Mode: mr.ModeRun, Trigger: mr.TriggerSchedule}
	err = d.Flows.StartFlow(ctx, in)
	var exists *sfntypes.ExecutionAlreadyExists
	if errors.As(err, &exists) {
		return in, false, nil
	}
	return in, err == nil, err
}

// dueMark is the run mark of a due schedule, or "" when it is not due.
func (s *Server) dueMark(ctx context.Context, d RecipeDeps, r mr.Recipe, flow, schedule string, now time.Time) (string, error) {
	if schedule == mr.ScheduleOnNewVersion {
		if flow != mr.FlowTrain {
			return "", nil
		}
		return newVersionMark(ctx, d, r)
	}
	slot, ok := LastSlot(schedule, now)
	if !ok || now.Sub(slot) >= RecipeTickWindow {
		return "", nil
	}
	return slot.Format("20060102T1504"), nil
}

// newVersionMark is "v<N>" when the table's latest data version is newer than the one the last train run read. A
// recipe that never trained waits for its first run by hand, so a new schedule does not start every finder at once.
func newVersionMark(ctx context.Context, d RecipeDeps, r mr.Recipe) (string, error) {
	data, err := d.Store.LatestData(ctx, r.Table)
	if errors.Is(err, mr.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	runs, err := d.Store.Runs(ctx, r.RecipeID, 0)
	if err != nil {
		return "", err
	}
	var last *mr.Run
	for i := range runs {
		run := &runs[i]
		if run.Flow == mr.FlowTrain && run.Blocks[mr.BlockData].OutputKey != "" && (last == nil || run.StartedAt.After(last.StartedAt)) {
			last = run
		}
	}
	if last == nil {
		return "", nil
	}
	read, err := readDataVersion(ctx, d, last.Blocks[mr.BlockData].OutputKey)
	if err != nil || data.Version <= read {
		return "", err
	}
	return fmt.Sprintf("v%d", data.Version), nil
}

func readDataVersion(ctx context.Context, d RecipeDeps, key string) (int, error) {
	raw, err := d.Outputs.ReadOutput(ctx, key)
	if err != nil {
		return 0, err
	}
	var env struct {
		Data struct {
			DataVersion int `json:"dataVersion"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return 0, fmt.Errorf("read the data version in %s: %w", key, err)
	}
	return env.Data.DataVersion, nil
}
