package recipefeatures

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/quannh0308/ceap/services/internal/ingest/personal"
	"github.com/quannh0308/ceap/services/internal/models/smapi"
)

// Online item sort keys: one scored batch row's stored features, and a history key's earlier rows.
const (
	RowPrefix     = "ROW#"
	HistoryPrefix = "HIST#"
)

// GetItemAPI reads one item.
type GetItemAPI interface {
	GetItem(ctx context.Context, in *dynamodb.GetItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error)
}

// DynamoOnline reads the online feature items the batch serve job wrote.
type DynamoOnline struct {
	DB    GetItemAPI
	Table string
}

func (o DynamoOnline) get(ctx context.Context, pk, sk string) (map[string]types.AttributeValue, error) {
	out, err := o.DB.GetItem(ctx, &dynamodb.GetItemInput{TableName: aws.String(o.Table), Key: map[string]types.AttributeValue{
		"pk": &types.AttributeValueMemberS{Value: pk}, "sk": &types.AttributeValueMemberS{Value: sk}}})
	if err != nil {
		return nil, fmt.Errorf("read online item %s/%s: %w", pk, sk, err)
	}
	return out.Item, nil
}

func (o DynamoOnline) Row(ctx context.Context, pk, entityKey string) (map[string]float64, error) {
	item, err := o.get(ctx, pk, RowPrefix+entityKey)
	if err != nil || item == nil {
		return nil, err
	}
	m, ok := item["features"].(*types.AttributeValueMemberM)
	if !ok {
		return nil, nil
	}
	row := make(map[string]float64, len(m.Value))
	for k, v := range m.Value {
		if n, ok := v.(*types.AttributeValueMemberN); ok {
			if f, err := strconv.ParseFloat(n.Value, 64); err == nil {
				row[k] = f
			}
		}
	}
	return row, nil
}

func (o DynamoOnline) History(ctx context.Context, pk, key string) (*HistoryItem, error) {
	item, err := o.get(ctx, pk, HistoryPrefix+key)
	if err != nil || item == nil {
		return nil, err
	}
	s, ok := item["rows"].(*types.AttributeValueMemberS)
	if !ok {
		return nil, nil
	}
	return ReadHistory(s.Value)
}

// InvokeModelAPI calls one Bedrock model.
type InvokeModelAPI interface {
	InvokeModel(ctx context.Context, in *bedrockruntime.InvokeModelInput, opts ...func(*bedrockruntime.Options)) (*bedrockruntime.InvokeModelOutput, error)
}

// TextChars is the longest text the batch embeds; longer text is cut, as the batch cuts it.
const TextChars = 8000

// BedrockEmbedder embeds a text as the batch does: masked by the shared personal-data patterns, cut to TextChars,
// at the version's dimensions with normalising, and read back as float32 values.
type BedrockEmbedder struct{ Client InvokeModelAPI }

func (b BedrockEmbedder) Embed(ctx context.Context, e Embedding, value string) ([]float64, error) {
	if e.Kind != "" && e.Kind != "text" {
		return nil, fmt.Errorf("%w: a %s input is embedded only in batch", ErrNotServable, e.Kind)
	}
	masked, _ := personal.MaskText(value)
	if r := []rune(masked); len(r) > TextChars {
		masked = string(r[:TextChars])
	}
	if masked == "" {
		masked = " "
	}
	body, err := json.Marshal(map[string]any{"inputText": masked, "dimensions": e.Dims, "normalize": true})
	if err != nil {
		return nil, err
	}
	out, err := b.Client.InvokeModel(ctx, &bedrockruntime.InvokeModelInput{ModelId: aws.String(e.Model), Body: body,
		ContentType: aws.String("application/json"), Accept: aws.String("application/json")})
	if err != nil {
		return nil, fmt.Errorf("embed %s: %w", e.Column, err)
	}
	var got struct {
		Embedding []float64 `json:"embedding"`
	}
	if err := json.Unmarshal(out.Body, &got); err != nil {
		return nil, fmt.Errorf("read the embedding of %s: %w", e.Column, err)
	}
	for i, v := range got.Embedding {
		got.Embedding[i] = float64(float32(v))
	}
	return got.Embedding, nil
}

// Invoker calls one endpoint; *smapi.Client is one.
type Invoker interface {
	Invoke(ctx context.Context, endpoint, contentType, accept string, body []byte) (smapi.Invoked, error)
}

// SageMakerEndpoint scores one record on an endpoint running deep/infer.py. Each production variant is named for the
// version it serves, so the reply says which version answered.
type SageMakerEndpoint struct{ Client Invoker }

var variantVersion = regexp.MustCompile(`^v(\d+)(-|$)`)

// VariantName is the production variant of one model version.
func VariantName(version int) string { return "v" + strconv.Itoa(version) }

// VariantVersion is the version a variant name serves, or 0.
func VariantVersion(name string) int {
	m := variantVersion.FindStringSubmatch(name)
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

func (s SageMakerEndpoint) Score(ctx context.Context, endpoint string, record map[string]any) (score, chance float64, served int, err error) {
	body, err := json.Marshal(record)
	if err != nil {
		return 0, 0, 0, err
	}
	out, err := s.Client.Invoke(ctx, endpoint, "application/json", "application/jsonlines", body)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("call endpoint %s: %w", endpoint, err)
	}
	line, _, _ := strings.Cut(strings.TrimSpace(string(out.Body)), "\n")
	var got struct {
		Score  *float64 `json:"score"`
		Chance *float64 `json:"chance"`
	}
	if err := json.Unmarshal([]byte(line), &got); err != nil || got.Score == nil {
		return 0, 0, 0, fmt.Errorf("endpoint %s gave no score: %q", endpoint, line)
	}
	chance = *got.Score
	if got.Chance != nil {
		chance = *got.Chance
	}
	return *got.Score, chance, VariantVersion(out.Variant), nil
}
