package ragenrich

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	ddbtypes "github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/aws/aws-sdk-go-v2/service/s3vectors"
	"github.com/aws/aws-sdk-go-v2/service/s3vectors/document"
	vectypes "github.com/aws/aws-sdk-go-v2/service/s3vectors/types"
)

const (
	putBatch     = 500
	textMetadata = "text"
	sourcePrefix = "src#"
)

type InvokeAPI interface {
	InvokeModel(ctx context.Context, in *bedrockruntime.InvokeModelInput, opts ...func(*bedrockruntime.Options)) (*bedrockruntime.InvokeModelOutput, error)
}

// EmbedAPI is a client that records each embedding in the cost ledger, such as llm.Metered.
type EmbedAPI interface {
	Embed(ctx context.Context, in *bedrockruntime.InvokeModelInput, opts ...func(*bedrockruntime.Options)) (*bedrockruntime.InvokeModelOutput, error)
}

type BedrockEmbedder struct {
	Client InvokeAPI
	Model  string
}

func (b BedrockEmbedder) Embed(ctx context.Context, text string) (Embedding, error) {
	body, err := json.Marshal(map[string]any{"inputText": text, "dimensions": Dimension, "normalize": true})
	if err != nil {
		return Embedding{}, fmt.Errorf("encode embedding request: %w", err)
	}
	in := &bedrockruntime.InvokeModelInput{
		ModelId: aws.String(b.Model), Body: body, ContentType: aws.String("application/json"), Accept: aws.String("application/json"),
	}
	call := b.Client.InvokeModel
	if m, ok := b.Client.(EmbedAPI); ok {
		call = m.Embed
	}
	out, err := call(ctx, in)
	if err != nil {
		return Embedding{}, fmt.Errorf("embed with %s: %w", b.Model, err)
	}
	var reply struct {
		Embedding []float32 `json:"embedding"`
		Tokens    int       `json:"inputTextTokenCount"`
	}
	if err := json.Unmarshal(out.Body, &reply); err != nil || len(reply.Embedding) != Dimension {
		return Embedding{}, fmt.Errorf("embedding from %s has %d values: %w", b.Model, len(reply.Embedding), ErrBadRequest)
	}
	return Embedding{Vector: reply.Embedding, Tokens: reply.Tokens}, nil
}

type VectorsAPI interface {
	GetIndex(ctx context.Context, in *s3vectors.GetIndexInput, opts ...func(*s3vectors.Options)) (*s3vectors.GetIndexOutput, error)
	CreateIndex(ctx context.Context, in *s3vectors.CreateIndexInput, opts ...func(*s3vectors.Options)) (*s3vectors.CreateIndexOutput, error)
	PutVectors(ctx context.Context, in *s3vectors.PutVectorsInput, opts ...func(*s3vectors.Options)) (*s3vectors.PutVectorsOutput, error)
	DeleteVectors(ctx context.Context, in *s3vectors.DeleteVectorsInput, opts ...func(*s3vectors.Options)) (*s3vectors.DeleteVectorsOutput, error)
	QueryVectors(ctx context.Context, in *s3vectors.QueryVectorsInput, opts ...func(*s3vectors.Options)) (*s3vectors.QueryVectorsOutput, error)
	ListIndexes(ctx context.Context, in *s3vectors.ListIndexesInput, opts ...func(*s3vectors.Options)) (*s3vectors.ListIndexesOutput, error)
	DeleteIndex(ctx context.Context, in *s3vectors.DeleteIndexInput, opts ...func(*s3vectors.Options)) (*s3vectors.DeleteIndexOutput, error)
}

type S3Vectors struct {
	Client VectorsAPI
	Bucket string
}

func (s S3Vectors) EnsureIndex(ctx context.Context, index string) error {
	_, err := s.Client.GetIndex(ctx, &s3vectors.GetIndexInput{VectorBucketName: aws.String(s.Bucket), IndexName: aws.String(index)})
	var missing *vectypes.NotFoundException
	if !errors.As(err, &missing) {
		return err
	}
	_, err = s.Client.CreateIndex(ctx, &s3vectors.CreateIndexInput{
		VectorBucketName: aws.String(s.Bucket), IndexName: aws.String(index), Dimension: aws.Int32(Dimension),
		DataType: vectypes.DataTypeFloat32, DistanceMetric: vectypes.DistanceMetricCosine,
		MetadataConfiguration: &vectypes.MetadataConfiguration{NonFilterableMetadataKeys: []string{textMetadata}},
	})
	var conflict *vectypes.ConflictException
	if err != nil && !errors.As(err, &conflict) {
		return fmt.Errorf("create index %s: %w", index, err)
	}
	return nil
}

func (s S3Vectors) PutPassages(ctx context.Context, index string, passages []Passage) error {
	for start := 0; start < len(passages); start += putBatch {
		part := passages[start:min(start+putBatch, len(passages))]
		vectors := make([]vectypes.PutInputVector, len(part))
		for i, p := range part {
			meta := map[string]any{"sourceId": p.SourceID, "datasetId": p.DatasetID, "datasetVersion": p.DatasetVersion, "offset": p.Offset, textMetadata: p.Text}
			vectors[i] = vectypes.PutInputVector{
				Key: aws.String(p.Key), Data: &vectypes.VectorDataMemberFloat32{Value: p.Vector}, Metadata: document.NewLazyDocument(meta),
			}
		}
		if _, err := s.Client.PutVectors(ctx, &s3vectors.PutVectorsInput{VectorBucketName: aws.String(s.Bucket), IndexName: aws.String(index), Vectors: vectors}); err != nil {
			return fmt.Errorf("put %d vectors into %s: %w", len(vectors), index, err)
		}
	}
	return nil
}

func (s S3Vectors) DeletePassages(ctx context.Context, index string, keys []string) error {
	_, err := s.Client.DeleteVectors(ctx, &s3vectors.DeleteVectorsInput{VectorBucketName: aws.String(s.Bucket), IndexName: aws.String(index), Keys: keys})
	if err != nil {
		return fmt.Errorf("delete %d vectors from %s: %w", len(keys), index, err)
	}
	return nil
}

func (s S3Vectors) QueryPassages(ctx context.Context, index string, vector []float32, topK int, scope Scope) ([]Passage, error) {
	in := &s3vectors.QueryVectorsInput{
		VectorBucketName: aws.String(s.Bucket), IndexName: aws.String(index), TopK: aws.Int32(int32(topK)),
		QueryVector: &vectypes.VectorDataMemberFloat32{Value: vector}, ReturnMetadata: true, ReturnDistance: true,
	}
	if filter := BuildQueryFilter(scope); filter != nil {
		in.Filter = document.NewLazyDocument(filter)
	}
	out, err := s.Client.QueryVectors(ctx, in)
	var missing *vectypes.NotFoundException
	if errors.As(err, &missing) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("query %s: %w", index, err)
	}
	passages := make([]Passage, 0, len(out.Vectors))
	for _, v := range out.Vectors {
		p, err := readPassage(v)
		if err != nil {
			return nil, err
		}
		passages = append(passages, p)
	}
	return passages, nil
}

func BuildQueryFilter(s Scope) map[string]any {
	var parts []any
	if s.SourceID != "" {
		parts = append(parts, map[string]any{"sourceId": map[string]any{"$eq": s.SourceID}})
	}
	if s.Exclude != nil {
		parts = append(parts, buildExcludeFilter(*s.Exclude))
	}
	switch len(parts) {
	case 0:
		return nil
	case 1:
		return parts[0].(map[string]any)
	}
	return map[string]any{"$and": parts}
}

func buildExcludeFilter(e Exclude) map[string]any {
	return map[string]any{"$or": []any{
		map[string]any{"datasetId": map[string]any{"$ne": e.DatasetID}},
		map[string]any{"sourceId": map[string]any{"$ne": e.SourceID}},
	}}
}

func readPassage(v vectypes.QueryOutputVector) (Passage, error) {
	meta := map[string]any{}
	if v.Metadata != nil {
		raw, err := v.Metadata.MarshalSmithyDocument()
		if err == nil {
			err = json.Unmarshal(raw, &meta)
		}
		if err != nil {
			return Passage{}, fmt.Errorf("read metadata of %s: %w", aws.ToString(v.Key), err)
		}
	}
	p := Passage{
		Key: aws.ToString(v.Key), SourceID: metaString(meta, "sourceId"), DatasetID: metaString(meta, "datasetId"),
		DatasetVersion: metaInt(meta, "datasetVersion"), Offset: metaInt(meta, "offset"), Text: metaString(meta, textMetadata),
	}
	if v.Distance != nil {
		p.Score = 1 - float64(*v.Distance)
	}
	return p, nil
}

func metaString(meta map[string]any, key string) string {
	v, _ := meta[key].(string)
	return v
}

func metaInt(meta map[string]any, key string) int {
	switch v := meta[key].(type) {
	case float64:
		return int(v)
	case interface{ Int64() (int64, error) }:
		n, _ := v.Int64()
		return int(n)
	}
	return 0
}

func (s S3Vectors) DeleteIndexes(ctx context.Context, prefix string) (int, error) {
	deleted := 0
	var token *string
	for {
		out, err := s.Client.ListIndexes(ctx, &s3vectors.ListIndexesInput{VectorBucketName: aws.String(s.Bucket), Prefix: aws.String(prefix), NextToken: token})
		if err != nil {
			return deleted, fmt.Errorf("list indexes: %w", err)
		}
		for _, ix := range out.Indexes {
			if _, err := s.Client.DeleteIndex(ctx, &s3vectors.DeleteIndexInput{VectorBucketName: aws.String(s.Bucket), IndexName: ix.IndexName}); err != nil {
				return deleted, fmt.Errorf("delete index %s: %w", aws.ToString(ix.IndexName), err)
			}
			deleted++
		}
		if token = out.NextToken; token == nil {
			return deleted, nil
		}
	}
}

type ItemAPI interface {
	GetItem(ctx context.Context, in *dynamodb.GetItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error)
	PutItem(ctx context.Context, in *dynamodb.PutItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error)
}

type DynamoSources struct {
	Client ItemAPI
	Table  string
}

func sourceKey(index, sourceID string) map[string]ddbtypes.AttributeValue {
	return map[string]ddbtypes.AttributeValue{"key": &ddbtypes.AttributeValueMemberS{Value: sourcePrefix + index + "#" + sourceID}}
}

func (d DynamoSources) GetSource(ctx context.Context, index, sourceID string) (SourceState, bool, error) {
	out, err := d.Client.GetItem(ctx, &dynamodb.GetItemInput{TableName: aws.String(d.Table), Key: sourceKey(index, sourceID), ConsistentRead: aws.Bool(true)})
	if err != nil {
		return SourceState{}, false, fmt.Errorf("read source %s of %s: %w", sourceID, index, err)
	}
	if len(out.Item) == 0 {
		return SourceState{}, false, nil
	}
	s := SourceState{Index: index, SourceID: sourceID, ContentHash: readString(out.Item, "contentHash"), EmbeddingModel: readString(out.Item, "embeddingModel")}
	s.Passages, _ = strconv.Atoi(readNumber(out.Item, "passages"))
	s.DatasetVersion, _ = strconv.Atoi(readNumber(out.Item, "datasetVersion"))
	s.IndexedAt, _ = time.Parse(time.RFC3339, readString(out.Item, "indexedAt"))
	return s, true, nil
}

func (d DynamoSources) PutSource(ctx context.Context, s SourceState) error {
	item := sourceKey(s.Index, s.SourceID)
	item["contentHash"] = &ddbtypes.AttributeValueMemberS{Value: s.ContentHash}
	item["embeddingModel"] = &ddbtypes.AttributeValueMemberS{Value: s.EmbeddingModel}
	item["passages"] = &ddbtypes.AttributeValueMemberN{Value: strconv.Itoa(s.Passages)}
	item["datasetVersion"] = &ddbtypes.AttributeValueMemberN{Value: strconv.Itoa(s.DatasetVersion)}
	item["indexedAt"] = &ddbtypes.AttributeValueMemberS{Value: s.IndexedAt.UTC().Format(time.RFC3339)}
	if _, err := d.Client.PutItem(ctx, &dynamodb.PutItemInput{TableName: aws.String(d.Table), Item: item}); err != nil {
		return fmt.Errorf("record source %s of %s: %w", s.SourceID, s.Index, err)
	}
	return nil
}

func readString(item map[string]ddbtypes.AttributeValue, name string) string {
	if v, ok := item[name].(*ddbtypes.AttributeValueMemberS); ok {
		return v.Value
	}
	return ""
}

func readNumber(item map[string]ddbtypes.AttributeValue, name string) string {
	if v, ok := item[name].(*ddbtypes.AttributeValueMemberN); ok {
		return v.Value
	}
	return ""
}
