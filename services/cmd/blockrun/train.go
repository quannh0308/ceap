package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"io"
	"os"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/quannh0308/ceap/services/internal/models/brain"
	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
)

const (
	recipeJob     = "recipe"
	targetUSD     = 0.10
	targetMinutes = 30
	trainUSD      = 0.50
	trainMinutes  = 30
	byAuto        = "auto-promotion"
)

type objectReader interface {
	GetObject(ctx context.Context, in *s3.GetObjectInput, opts ...func(*s3.Options)) (*s3.GetObjectOutput, error)
}

type trainDeps struct {
	store   *mr.Store
	objects objectReader
	bucket  string
	now     func() time.Time
	starter flowStarter
}

var (
	depsOnce sync.Once
	deps     *trainDeps
)

func blockDeps() *trainDeps {
	depsOnce.Do(func() {
		cfg, err := awsconfig.LoadDefaultConfig(context.Background())
		if err != nil {
			panic(fmt.Sprintf("load AWS config: %v", err))
		}
		objects, bucket := s3.NewFromConfig(cfg), os.Getenv("CEAP_ARTIFACTS_BUCKET")
		store := mr.NewStore(dynamodb.NewFromConfig(cfg), objects, os.Getenv("CEAP_TABLE_NAME"), bucket)
		store.PostMoveHooks = append(store.PostMoveHooks, mr.SyncAfterMove(lambda.NewFromConfig(cfg), os.Getenv("CEAP_REGISTRY_SYNC_FUNCTION")),
			mr.EndpointsAfterMove(lambda.NewFromConfig(cfg), os.Getenv("CEAP_ENDPOINTS_FUNCTION")))
		deps = &trainDeps{store: store, objects: objects, bucket: bucket, now: time.Now, starter: sfnStarter{}}
	})
	return deps
}

func recipeJobName() string { return fmt.Sprintf("ceap-%s-%s", os.Getenv("CEAP_STAGE"), recipeJob) }

func lambdaHandler(run func(*trainDeps, context.Context, *runner.BlockInput) (runner.Output, error)) runner.Handler {
	return runner.Handler{Kind: runner.KindLambda, Run: func(ctx context.Context, b *runner.BlockInput) (runner.Output, error) {
		return run(blockDeps(), ctx, b)
	}}
}

func dataHandler() runner.Handler     { return lambdaHandler((*trainDeps).runData) }
func featuresHandler() runner.Handler { return lambdaHandler((*trainDeps).runFeatures) }
func judgeHandler() runner.Handler    { return lambdaHandler((*trainDeps).runJudge) }
func acceptHandler() runner.Handler   { return lambdaHandler((*trainDeps).runAccept) }

func targetHandler() runner.Handler {
	return runner.Handler{Kind: runner.KindGlue, Job: recipeJobName(), USD: targetUSD, Minutes: targetMinutes}
}

func trainHandler() runner.Handler {
	return runner.Handler{Kind: runner.KindGlue, Job: recipeJobName(), USD: trainUSD, Minutes: trainMinutes, Candidates: trainCandidates}
}

func permanent(format string, a ...any) error {
	return &runner.BlockPermanent{Words: fmt.Sprintf(format, a...)}
}

func (d *trainDeps) runData(ctx context.Context, b *runner.BlockInput) (runner.Output, error) {
	c, err := mr.Compile(b.Recipe)
	if err != nil {
		return runner.Output{}, permanent("%v", err)
	}
	data, err := d.store.LatestData(ctx, b.Recipe.Table)
	if errors.Is(err, mr.ErrNotFound) {
		return runner.Output{}, permanent("the table %s has no stored data version", b.Recipe.Table)
	}
	if err != nil {
		return runner.Output{}, err
	}
	if data.RowCount <= 0 {
		return runner.Output{}, permanent("the table %s has no rows", b.Recipe.Table)
	}
	next, err := d.store.NextModel(ctx, b.Flow.RecipeID)
	if err != nil {
		return runner.Output{}, err
	}
	settings, _ := mr.Settings[mr.DataSettings](b.Recipe.Block(mr.BlockData))
	filters := []string{}
	for _, f := range settings.Filters {
		filters = append(filters, f.Name)
	}
	out := map[string]any{"rows": map[string]any{"table": data.Table, "snapshot": nil}, "rowCount": data.RowCount, "timeColumn": timeColumn(c),
		"filtersApplied": filters, "dataVersion": data.Version, "newModel": next, "modelPath": mr.ModelPath(b.Flow.RecipeID, next), "compiled": c}
	words := fmt.Sprintf("Read %s, version %d, with %d rows; this run trains model version %d.", data.Table, data.Version, data.RowCount, next)
	return runner.Output{Data: out, Counts: runner.Counts{In: data.RowCount, Out: data.RowCount}, Sentence: words}, nil
}

func timeColumn(c mr.Compiled) string {
	switch {
	case c.Brain != nil:
		return c.Brain.Entity.Time
	case c.Forecast != nil:
		return "day"
	case c.Plan != nil && c.Plan.Orders != nil:
		return c.Plan.Orders.Ordered
	}
	return ""
}

func (d *trainDeps) runFeatures(_ context.Context, b *runner.BlockInput) (runner.Output, error) {
	c, err := compiledOf(b.Main)
	if err != nil {
		return runner.Output{}, err
	}
	out := map[string]any{"keyColumns": b.Recipe.Unit.Key}
	var words string
	switch {
	case c.Forecast != nil:
		out["columns"] = []string{"series", "hour", "weekday", "month", "holiday", "lag_a", "lag_b", "lag_c", "level"}
		out["settings"] = map[string]any{"lags": c.Forecast.Lags, "calendar": c.Forecast.Calendar, "holidays": c.Forecast.Holidays}
		words = fmt.Sprintf("Forecast features are built per fold in train: lags %v, calendar and holidays.", c.Forecast.Lags)
	case c.Brain != nil:
		cols := append(append(append([]string{}, c.Brain.Numbers...), c.Brain.Categories...), c.Brain.Amounts...)
		out["columns"], out["asOf"] = cols, c.Brain.Entity.Time
		words = fmt.Sprintf("Features from %d columns of %s, with %d leakage columns left out.", len(cols), c.Brain.Entity.Table, len(c.Brain.Leakage))
	case c.Segment != nil:
		out["columns"] = c.Segment.Key
		words = "Segment features are the default column profile of " + c.Segment.Table + "."
	default:
		out["columns"] = []string{}
		n, noun := planTables(c.Plan), "tables"
		if n == 1 {
			noun = "table"
		}
		words = fmt.Sprintf("Left the features to the train step, which builds them from %d %s of your data.", n, noun)
	}
	return runner.Output{Data: out, Sentence: words}, nil
}

func compiledOf(env *runner.Envelope) (mr.Compiled, error) {
	if env == nil {
		return mr.Compiled{}, permanent("no main input to read")
	}
	raw, err := json.Marshal(env.Data["compiled"])
	if err != nil {
		return mr.Compiled{}, permanent("the compiled recipe cannot be read: %v", err)
	}
	var c mr.Compiled
	if err := json.Unmarshal(raw, &c); err != nil || c.Purpose == "" {
		return mr.Compiled{}, permanent("the data block's output holds no compiled recipe")
	}
	return c, nil
}

func (d *trainDeps) readEnvelope(ctx context.Context, key string) (*runner.Envelope, error) {
	out, err := d.objects.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(d.bucket), Key: aws.String(key)})
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", key, err)
	}
	defer out.Body.Close()
	raw, err := io.ReadAll(out.Body)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", key, err)
	}
	var env runner.Envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, permanent("%s is not JSON: %v", key, err)
	}
	return &env, nil
}

func (d *trainDeps) carried(ctx context.Context, b *runner.BlockInput, block string) (*runner.Envelope, error) {
	k, ok := b.Carry[block]
	if !ok {
		return nil, permanent("the %s block has no output of %s", b.Block, block)
	}
	return d.readEnvelope(ctx, k)
}

// planTables counts the tables an outcome plan reads, which the train step builds its features from.
func planTables(p *brain.Plan) int {
	if p == nil {
		return 1
	}
	n := 0
	for _, t := range []*brain.Table{p.Orders, p.Reviews, p.People, p.Lines, p.Products} {
		if t != nil {
			n++
		}
	}
	return max(n, 1)
}
