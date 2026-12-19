package api

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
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
)

const (
	askMaxTokens   = 2000
	askCallTimeout = 25 * time.Second
)

// askPrices are the US dollars per 1,000 input and output tokens of the models a free ask may use.
var askPrices = map[string][2]float64{
	"anthropic.claude-haiku-4-5":  {0.001, 0.005},
	"anthropic.claude-sonnet-4-6": {0.003, 0.015},
	"amazon.nova-lite":            {0.00006, 0.00024},
	"amazon.nova-pro":             {0.0008, 0.0032},
}

func priceOf(model string) [2]float64 {
	for prefix, p := range askPrices {
		if strings.Contains(model, prefix) {
			return p
		}
	}
	return [2]float64{0.003, 0.015}
}

func newBedrockModel(client llm.Converser, model string) BedrockModel {
	price := priceOf(model)
	return BedrockModel{Client: client, ModelID: model, InPer1K: price[0], OutPer1K: price[1], MaxTokens: askMaxTokens, CallTimeout: askCallTimeout}
}

type lambdaHeavy struct {
	client   *lambda.Client
	function string
}

func (h lambdaHeavy) InvokeHeavy(ctx context.Context, payload []byte) error {
	_, err := h.client.Invoke(ctx, &lambda.InvokeInput{FunctionName: aws.String(h.function), InvocationType: types.InvocationTypeEvent, Payload: payload})
	return err
}

// NewFreeAskDeps builds the free ask deps from the stage's environment; a stage with no ask model gets none.
func NewFreeAskDeps(awsCfg aws.Config, cfg config.Config, getenv func(string) string) FreeAskDeps {
	model := getenv("CEAP_ASK_MODEL_ID")
	if model == "" {
		return FreeAskDeps{}
	}
	client := llm.NewGuardedClient(bedrockruntime.NewFromConfig(awsCfg), "ask", slog.Default())
	words := getenv("CEAP_ASK_WORDS_MODEL_ID")
	if words == "" {
		words = model
	}
	d := FreeAskDeps{
		Model:     newBedrockModel(client, model),
		Words:     newBedrockModel(client, words),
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
