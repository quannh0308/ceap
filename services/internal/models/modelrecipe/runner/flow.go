package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatch"
	cwtypes "github.com/aws/aws-sdk-go-v2/service/cloudwatch/types"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/plain"
)

const (
	Namespace     = "CEAP/Recipes"
	MetricFlowRun = "FlowRuns"
	MetricFlowBad = "FlowFailures"
)

type Metrics interface {
	PutMetricData(ctx context.Context, in *cloudwatch.PutMetricDataInput, opts ...func(*cloudwatch.Options)) (*cloudwatch.PutMetricDataOutput, error)
	PutMetricAlarm(ctx context.Context, in *cloudwatch.PutMetricAlarmInput, opts ...func(*cloudwatch.Options)) (*cloudwatch.PutMetricAlarmOutput, error)
}

func (r *Runner) park(ctx context.Context, req Request) (Response, error) {
	if _, err := r.Store.ParkRun(ctx, req.Input, req.Block); err != nil {
		return Response{}, err
	}
	return Response{Input: req.Input, Carry: req.Carry, Waiting: req.State}, r.Store.ReleaseSlot(ctx, req.Execution)
}

// ownWords puts CEAP's own mark on a sentence CEAP wrote, so a run record reads it as CEAP's words and never as an
// unexpected error; a sentence that already carries a mark keeps it. Only CEAP's own sentences may come here.
func ownWords(words string) string {
	if w, ok := plain.Owned(words); words == "" || (ok && w != strings.TrimSpace(words)) {
		return words
	}
	return ownedMark + words
}

func (r *Runner) finish(ctx context.Context, req Request) (Response, error) {
	state, words := mr.RunPassed, ""
	if req.State == mr.RunFailed {
		state = mr.RunFailed
		raw := errorWords(req.Error)
		data := ""
		if plain.Denied(raw) {
			data = r.deniedData(ctx, req.Input)
		}
		var wasRaw bool
		block := r.failedBlock(ctx, req.Input)
		words, wasRaw = plain.Worded(raw, block, data)
		words = ownWords(words)
		if cause, link, ok := jobCause(req.Error); ok {
			words = fmt.Sprintf("%sThe %s step stopped: %s.", ownedMark, block, cause)
			r.recordFailedStep(ctx, req.Input, block, words, link)
		}
		if owned, _ := plain.Owned(raw); wasRaw || plain.Scrub(owned) != owned {
			slog.ErrorContext(ctx, "recipe run failed on a raw error", "recipe", req.Input.RecipeID, "run", req.Input.RunID, "flow", req.Input.Flow, "block", block, "error", raw, "cause", string(req.Error))
		}
	}
	if err := r.Store.FinishRun(ctx, req.Input, state, words); err != nil {
		return Response{}, err
	}
	var err error
	switch {
	case state == mr.RunFailed:
		err = r.countFailure(ctx, req.Input)
	case req.Input.Trigger == mr.TriggerSchedule:
		err = r.Store.ClearFailures(ctx, req.Input.RecipeID, req.Input.Flow)
	}
	if err != nil {
		return Response{}, err
	}
	if err := r.publishFlow(ctx, req.Input.RecipeID, state == mr.RunFailed); err != nil {
		return Response{}, err
	}
	if err := r.checkPages(ctx, req.Input); err != nil {
		return Response{}, err
	}
	return Response{Input: req.Input, Carry: req.Carry}, r.Store.ReleaseSlot(ctx, req.Execution)
}

// checkPages runs CEAP's own page check on the run that just finished and records it under the recipe's family, where
// the family's Quality page reads it as an issue.
func (r *Runner) checkPages(ctx context.Context, in mr.FlowInput) error {
	run, err := r.Store.JoinedRun(ctx, in.RecipeID, in.Flow, in.RunID)
	if err != nil {
		return err
	}
	v, err := r.Store.GetVersion(ctx, in.RecipeID, in.RecipeVersion)
	if err != nil {
		return nil
	}
	rec, err := v.Recipe()
	if err != nil {
		return nil
	}
	c := mr.PageCheck{RecipeID: in.RecipeID, Title: rec.Title, RunID: in.RunID, Hits: mr.CheckRun(run), At: r.Now().UTC()}
	return r.Store.PutPageCheck(ctx, rec.Family, c)
}

func (r *Runner) countFailure(ctx context.Context, in mr.FlowInput) error {
	if in.Trigger != mr.TriggerSchedule {
		return nil
	}
	_, err := r.Store.CountFailure(ctx, in.RecipeID, in.Flow)
	return err
}

// deniedData names the data the failed step reads: its tables and their versions, from the recipe version the run ran.
func (r *Runner) deniedData(ctx context.Context, in mr.FlowInput) string {
	block := r.failedBlock(ctx, in)
	v, err := r.Store.GetVersion(ctx, in.RecipeID, in.RecipeVersion)
	if err != nil {
		return ""
	}
	rec, err := v.Recipe()
	if err != nil {
		return ""
	}
	var tables []string
	for _, p := range mr.Pins(rec) {
		if p.Block == block {
			tables = append(tables, fmt.Sprintf("%s version %d", p.Table, p.Version))
		}
	}
	if len(tables) == 0 {
		tables = []string{rec.Table}
	}
	what := strings.Join(slices.Compact(tables), " and ")
	if block != "" {
		what += ", which the " + block + " step reads"
	}
	return what
}

// failedBlock is the first block of the run that did not pass, the step a failure stopped; "" when unknown.
func (r *Runner) failedBlock(ctx context.Context, in mr.FlowInput) string {
	run, err := r.Store.JoinedRun(ctx, in.RecipeID, in.Flow, in.RunID)
	if err != nil {
		return ""
	}
	for _, b := range blocksOf(in) {
		if st := run.Blocks[b].State; st != mr.RunPassed && st != KindCarried {
			return b
		}
	}
	return ""
}

func errorWords(raw json.RawMessage) string {
	var e struct {
		Error string `json:"Error"`
		Cause string `json:"Cause"`
	}
	if json.Unmarshal(raw, &e) != nil {
		return strings.TrimSpace(string(raw))
	}
	var cause struct {
		ErrorMessage string `json:"errorMessage"`
	}
	if json.Unmarshal([]byte(e.Cause), &cause) == nil && cause.ErrorMessage != "" {
		return cause.ErrorMessage
	}
	return strings.TrimSpace(e.Error + ": " + e.Cause)
}

func dims(pairs ...string) []cwtypes.Dimension {
	out := make([]cwtypes.Dimension, 0, len(pairs)/2)
	for i := 0; i+1 < len(pairs); i += 2 {
		out = append(out, cwtypes.Dimension{Name: aws.String(pairs[i]), Value: aws.String(pairs[i+1])})
	}
	return out
}

func datum(name string, v float64, unit cwtypes.StandardUnit, d []cwtypes.Dimension) cwtypes.MetricDatum {
	return cwtypes.MetricDatum{MetricName: aws.String(name), Value: aws.Float64(v), Unit: unit, Dimensions: d}
}

func (r *Runner) publishBlock(ctx context.Context, recipeID, block string, env Envelope, rejected map[string]int64, failed bool) error {
	if r.Metrics == nil {
		return nil
	}
	d := dims("Recipe", recipeID, "Block", block)
	data := []cwtypes.MetricDatum{datum("Runs", 1, cwtypes.StandardUnitCount, d)}
	if failed {
		data = append(data, datum("Failures", 1, cwtypes.StandardUnitCount, d))
	} else {
		data = append(data, datum("DurationSeconds", seconds(env), cwtypes.StandardUnitSeconds, d),
			datum("RowsIn", float64(env.Counts.In), cwtypes.StandardUnitCount, d), datum("RowsOut", float64(env.Counts.Out), cwtypes.StandardUnitCount, d),
			datum("Rejected", float64(env.Counts.Rejected), cwtypes.StandardUnitCount, d))
	}
	for reason, n := range rejected {
		data = append(data, datum("Rejected", float64(n), cwtypes.StandardUnitCount, dims("Recipe", recipeID, "Block", block, "Reason", reason)))
	}
	_, err := r.Metrics.PutMetricData(ctx, &cloudwatch.PutMetricDataInput{Namespace: aws.String(Namespace), MetricData: data})
	if err != nil {
		return fmt.Errorf("publish the metrics of %s: %w", block, err)
	}
	return nil
}

func seconds(env Envelope) float64 {
	start, err1 := parseTime(env.StartedAt)
	end, err2 := parseTime(env.EndedAt)
	if err1 != nil || err2 != nil {
		return 0
	}
	return end.Sub(start).Seconds()
}

func (r *Runner) publishFlow(ctx context.Context, recipeID string, failed bool) error {
	if r.Metrics == nil {
		return nil
	}
	bad := 0.0
	if failed {
		bad = 1
	}
	d := dims("Recipe", recipeID)
	_, err := r.Metrics.PutMetricData(ctx, &cloudwatch.PutMetricDataInput{Namespace: aws.String(Namespace),
		MetricData: []cwtypes.MetricDatum{datum(MetricFlowRun, 1, cwtypes.StandardUnitCount, d), datum(MetricFlowBad, bad, cwtypes.StandardUnitCount, d)}})
	if err != nil {
		return fmt.Errorf("publish the flow metrics of %s: %w", recipeID, err)
	}
	return nil
}

func AlarmName(stage, recipeID string) string {
	return fmt.Sprintf("ceap-%s-recipe-%s-failed", stage, recipeID)
}

func (r *Runner) ensureAlarm(ctx context.Context, recipeID string) error {
	if r.Metrics == nil {
		return nil
	}
	_, err := r.Metrics.PutMetricAlarm(ctx, &cloudwatch.PutMetricAlarmInput{
		AlarmName: aws.String(AlarmName(r.Stage, recipeID)), AlarmDescription: aws.String("a flow of model recipe " + recipeID + " failed"),
		Namespace: aws.String(Namespace), MetricName: aws.String(MetricFlowBad), Dimensions: dims("Recipe", recipeID),
		Statistic: cwtypes.StatisticSum, Period: aws.Int32(60), EvaluationPeriods: aws.Int32(1), Threshold: aws.Float64(1),
		ComparisonOperator: cwtypes.ComparisonOperatorGreaterThanOrEqualToThreshold, TreatMissingData: aws.String("notBreaching"),
	})
	if err != nil {
		return fmt.Errorf("put the alarm of %s: %w", recipeID, err)
	}
	return nil
}
