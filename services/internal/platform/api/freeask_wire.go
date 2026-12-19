package api

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/athena"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/lambda/types"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/athenarun"
	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/platform/kb"
	"github.com/quannh0308/ceap/services/internal/platform/llm"
	"github.com/quannh0308/ceap/services/internal/platform/prices"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

const (
	askMaxTokens   = 2000
	askCallTimeout = 25 * time.Second
)

func newBedrockModel(client llm.Converser, model string) (BedrockModel, error) {
	price, err := prices.Price(model)
	if err != nil {
		return BedrockModel{}, err
	}
	return BedrockModel{Client: client, ModelID: model, InPer1K: price.InPer1K, OutPer1K: price.OutPer1K, MaxTokens: askMaxTokens, CallTimeout: askCallTimeout}, nil
}

type lambdaHeavy struct {
	client   *lambda.Client
	function string
}

func (h lambdaHeavy) InvokeHeavy(ctx context.Context, payload []byte) error {
	_, err := h.client.Invoke(ctx, &lambda.InvokeInput{FunctionName: aws.String(h.function), InvocationType: types.InvocationTypeEvent, Payload: payload})
	return err
}

// NewFreeAskDeps builds the free ask deps from the stage's environment; a stage with no ask model gets none. Every
// model try goes to the recorder, the cost ledger in the API.
func NewFreeAskDeps(awsCfg aws.Config, cfg config.Config, getenv func(string) string, recorder llm.Recorder) FreeAskDeps {
	model := getenv("CEAP_ASK_MODEL_ID")
	if model == "" {
		return FreeAskDeps{}
	}
	client := llm.NewGuardedClient(llm.NewMetered(bedrockruntime.NewFromConfig(awsCfg), recorder, store.FamilyOf), "ask", slog.Default())
	words := getenv("CEAP_ASK_WORDS_MODEL_ID")
	if words == "" {
		words = model
	}
	ask, err := newBedrockModel(client, model)
	if err != nil {
		slog.Error("free ask is off", "error", err)
		return FreeAskDeps{}
	}
	wording, err := newBedrockModel(client, words)
	if err != nil {
		slog.Error("free ask is off", "error", err)
		return FreeAskDeps{}
	}
	d := FreeAskDeps{
		Model:     ask,
		Words:     wording,
		Athena:    athenarun.Runner{Client: athena.NewFromConfig(awsCfg), Sleep: dataset.SleepContext},
		Workgroup: cfg.Workgroup, Catalog: cfg.TableCatalog,
	}
	lc := lambda.NewFromConfig(awsCfg)
	if f := getenv("CEAP_HEAVY_QUERY_FUNCTION"); f != "" {
		d.Heavy = lambdaHeavy{client: lc, function: f}
	}
	if id, ds := getenv("CEAP_KB_ID"), getenv("CEAP_KB_DATA_SOURCE"); id != "" && ds != "" {
		d.Knowledge = &kb.Client{HTTP: http.DefaultClient, Credentials: awsCfg.Credentials, Region: awsCfg.Region, KB: id, DataSource: ds, Now: time.Now}
	}
	if cfg.APIFunction != "" && d.Knowledge != nil {
		d.Refresh = LambdaMiner{Client: lc, Function: cfg.APIFunction}
	}
	return d
}
