package ragenrich

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	ddbtypes "github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/aws/aws-sdk-go-v2/service/s3vectors"
	"github.com/aws/aws-sdk-go-v2/service/s3vectors/document"
	vectypes "github.com/aws/aws-sdk-go-v2/service/s3vectors/types"
)

type fakeInvoke struct {
	body []byte
	in   *bedrockruntime.InvokeModelInput
	err  error
}

func (f *fakeInvoke) InvokeModel(_ context.Context, in *bedrockruntime.InvokeModelInput, _ ...func(*bedrockruntime.Options)) (*bedrockruntime.InvokeModelOutput, error) {
	f.in = in
	return &bedrockruntime.InvokeModelOutput{Body: f.body}, f.err
}

func TestBedrockEmbedderAsksForSmallNormalizedVectors(t *testing.T) {
	vec := make([]float32, Dimension)
	body, _ := json.Marshal(map[string]any{"embedding": vec, "inputTextTokenCount": 7})
	f := &fakeInvoke{body: body}
	e := BedrockEmbedder{Client: f, Model: "amazon.titan-embed-text-v2:0"}
	got, err := e.Embed(context.Background(), "zinc lace box")
	if err != nil || got.Tokens != 7 || len(got.Vector) != Dimension {
		t.Fatalf("embedding %+v err %v", got, err)
	}
	var sent map[string]any
	_ = json.Unmarshal(f.in.Body, &sent)
	if sent["dimensions"] != float64(Dimension) || sent["normalize"] != true || aws.ToString(f.in.ModelId) != "amazon.titan-embed-text-v2:0" {
		t.Fatalf("request %v", sent)
	}
	f.body = []byte(`{"embedding":[1,2]}`)
	if _, err := e.Embed(context.Background(), "x"); !errors.Is(err, ErrBadRequest) {
		t.Fatalf("short vector %v", err)
	}
	f.err = errBoom
	if _, err := e.Embed(context.Background(), "x"); !errors.Is(err, errBoom) {
		t.Fatalf("call err %v", err)
	}
}

type fakeVectorsAPI struct {
	getErr, createErr, putErr, deleteErr, queryErr, listErr, dropErr error
	created                                                          *s3vectors.CreateIndexInput
	puts                                                             []*s3vectors.PutVectorsInput
	deleted                                                          []string
	query                                                            *s3vectors.QueryVectorsInput
	reply                                                            []vectypes.QueryOutputVector
	pages                                                            [][]string
	dropped                                                          []string
}

func (f *fakeVectorsAPI) GetIndex(context.Context, *s3vectors.GetIndexInput, ...func(*s3vectors.Options)) (*s3vectors.GetIndexOutput, error) {
	return &s3vectors.GetIndexOutput{}, f.getErr
}

func (f *fakeVectorsAPI) CreateIndex(_ context.Context, in *s3vectors.CreateIndexInput, _ ...func(*s3vectors.Options)) (*s3vectors.CreateIndexOutput, error) {
	f.created = in
	return &s3vectors.CreateIndexOutput{}, f.createErr
}

func (f *fakeVectorsAPI) PutVectors(_ context.Context, in *s3vectors.PutVectorsInput, _ ...func(*s3vectors.Options)) (*s3vectors.PutVectorsOutput, error) {
	f.puts = append(f.puts, in)
	return &s3vectors.PutVectorsOutput{}, f.putErr
}

func (f *fakeVectorsAPI) DeleteVectors(_ context.Context, in *s3vectors.DeleteVectorsInput, _ ...func(*s3vectors.Options)) (*s3vectors.DeleteVectorsOutput, error) {
	f.deleted = append(f.deleted, in.Keys...)
	return &s3vectors.DeleteVectorsOutput{}, f.deleteErr
}

func (f *fakeVectorsAPI) QueryVectors(_ context.Context, in *s3vectors.QueryVectorsInput, _ ...func(*s3vectors.Options)) (*s3vectors.QueryVectorsOutput, error) {
	f.query = in
	return &s3vectors.QueryVectorsOutput{Vectors: f.reply}, f.queryErr
}

func (f *fakeVectorsAPI) ListIndexes(_ context.Context, in *s3vectors.ListIndexesInput, _ ...func(*s3vectors.Options)) (*s3vectors.ListIndexesOutput, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	page := 0
	if in.NextToken != nil {
		page = 1
	}
	out := &s3vectors.ListIndexesOutput{}
	for _, name := range f.pages[page] {
		out.Indexes = append(out.Indexes, vectypes.IndexSummary{IndexName: aws.String(name)})
	}
	if page+1 < len(f.pages) {
		out.NextToken = aws.String("next")
	}
	return out, nil
}

func (f *fakeVectorsAPI) DeleteIndex(_ context.Context, in *s3vectors.DeleteIndexInput, _ ...func(*s3vectors.Options)) (*s3vectors.DeleteIndexOutput, error) {
	f.dropped = append(f.dropped, aws.ToString(in.IndexName))
	return &s3vectors.DeleteIndexOutput{}, f.dropErr
}

func TestEnsureIndexCreatesAMissingCosineIndexOnce(t *testing.T) {
	f := &fakeVectorsAPI{}
	s := S3Vectors{Client: f, Bucket: "b"}
	if err := s.EnsureIndex(context.Background(), "ceap-dev-x"); err != nil || f.created != nil {
		t.Fatalf("existing index %v %+v", err, f.created)
	}
	f.getErr = &vectypes.NotFoundException{}
	if err := s.EnsureIndex(context.Background(), "ceap-dev-x"); err != nil {
		t.Fatal(err)
	}
	c := f.created
	if aws.ToInt32(c.Dimension) != Dimension || c.DistanceMetric != vectypes.DistanceMetricCosine || c.MetadataConfiguration.NonFilterableMetadataKeys[0] != "text" {
		t.Fatalf("create %+v", c)
	}
	f.createErr = &vectypes.ConflictException{}
	if err := s.EnsureIndex(context.Background(), "ceap-dev-x"); err != nil {
		t.Fatalf("a concurrent create %v", err)
	}
	f.createErr = errBoom
	if err := s.EnsureIndex(context.Background(), "ceap-dev-x"); !errors.Is(err, errBoom) {
		t.Fatalf("create err %v", err)
	}
	f.getErr = errBoom
	if err := s.EnsureIndex(context.Background(), "ceap-dev-x"); !errors.Is(err, errBoom) {
		t.Fatalf("get err %v", err)
	}
}

func TestPutAndDeletePassagesInBatches(t *testing.T) {
	f := &fakeVectorsAPI{}
	s := S3Vectors{Client: f, Bucket: "b"}
	passages := make([]Passage, 501)
	for i := range passages {
		passages[i] = Passage{Key: PassageKey("s", i), SourceID: "s", Vector: []float32{1}}
	}
	if err := s.PutPassages(context.Background(), "ceap-dev-x", passages); err != nil || len(f.puts) != 2 || len(f.puts[1].Vectors) != 1 {
		t.Fatalf("puts %d err %v", len(f.puts), err)
	}
	if err := s.DeletePassages(context.Background(), "ceap-dev-x", []string{"s#9"}); err != nil || f.deleted[0] != "s#9" {
		t.Fatalf("delete %v %v", f.deleted, err)
	}
	f.putErr, f.deleteErr = errBoom, errBoom
	if s.PutPassages(context.Background(), "i", passages) == nil || s.DeletePassages(context.Background(), "i", []string{"k"}) == nil {
		t.Fatal("errors were swallowed")
	}
}

func TestQueryPassagesReadsMetadataAndScores(t *testing.T) {
	meta := document.NewLazyDocument(map[string]any{"sourceId": "85123A", "datasetId": "cat", "datasetVersion": 3, "offset": 4, "text": "white heart"})
	f := &fakeVectorsAPI{reply: []vectypes.QueryOutputVector{{Key: aws.String("85123A#0"), Distance: aws.Float32(0.25), Metadata: meta}}}
	s := S3Vectors{Client: f, Bucket: "b"}
	got, err := s.QueryPassages(context.Background(), "ceap-dev-x", []float32{1}, 5, Scope{SourceID: "85123A", Exclude: &Exclude{DatasetID: "cat", SourceID: "85123A"}})
	if err != nil || len(got) != 1 {
		t.Fatalf("got %+v err %v", got, err)
	}
	p := got[0]
	if p.SourceID != "85123A" || p.DatasetID != "cat" || p.DatasetVersion != 3 || p.Offset != 4 || p.Text != "white heart" || p.Score != 0.75 {
		t.Fatalf("passage %+v", p)
	}
	if f.query.Filter == nil || !f.query.ReturnMetadata || aws.ToInt32(f.query.TopK) != 5 {
		t.Fatalf("query %+v", f.query)
	}
	f.queryErr = &vectypes.NotFoundException{}
	if got, err := s.QueryPassages(context.Background(), "ceap-dev-x", []float32{1}, 5, Scope{}); err != nil || got != nil {
		t.Fatalf("missing index %v %v", got, err)
	}
	f.queryErr = errBoom
	if _, err := s.QueryPassages(context.Background(), "ceap-dev-x", []float32{1}, 5, Scope{}); !errors.Is(err, errBoom) {
		t.Fatalf("query err %v", err)
	}
}

func TestTheQueryFilterScopesToTheSubjectAndKeepsTheExclude(t *testing.T) {
	cases := []struct {
		scope Scope
		want  string
	}{
		{Scope{}, `null`},
		{Scope{Exclude: &Exclude{DatasetID: "d", SourceID: "s"}}, `{"$or":[{"datasetId":{"$ne":"d"}},{"sourceId":{"$ne":"s"}}]}`},
		{Scope{SourceID: "s"}, `{"sourceId":{"$eq":"s"}}`},
		{Scope{SourceID: "s", Exclude: &Exclude{DatasetID: "d", SourceID: "s"}}, `{"$and":[{"sourceId":{"$eq":"s"}},{"$or":[{"datasetId":{"$ne":"d"}},{"sourceId":{"$ne":"s"}}]}]}`},
	}
	for _, c := range cases {
		raw, _ := json.Marshal(BuildQueryFilter(c.scope))
		if string(raw) != c.want {
			t.Errorf("filter %+v = %s, want %s", c.scope, raw, c.want)
		}
	}
	f := &fakeVectorsAPI{}
	if _, err := (S3Vectors{Client: f, Bucket: "b"}).QueryPassages(context.Background(), "ceap-dev-x", []float32{1}, 5, Scope{}); err != nil || f.query.Filter != nil {
		t.Fatalf("unscoped query %+v err %v", f.query, err)
	}
}

func TestScopeKeepsOnlyTheSubjectsPassagesOutsideTheExclude(t *testing.T) {
	s := Scope{SourceID: "a", Exclude: &Exclude{DatasetID: "d", SourceID: "a"}}
	if !s.Keeps(Passage{SourceID: "a", DatasetID: "cat"}) || s.Keeps(Passage{SourceID: "a", DatasetID: "d"}) || s.Keeps(Passage{SourceID: "b", DatasetID: "cat"}) {
		t.Fatal("scope")
	}
	if !(Scope{}).Keeps(Passage{SourceID: "z"}) {
		t.Fatal("empty scope")
	}
}

func TestDeleteIndexesWalksEveryPage(t *testing.T) {
	f := &fakeVectorsAPI{pages: [][]string{{"ceap-dev-a", "ceap-dev-b"}, {"ceap-dev-c"}}}
	s := S3Vectors{Client: f, Bucket: "b"}
	if n, err := s.DeleteIndexes(context.Background(), "ceap-dev-"); err != nil || n != 3 || len(f.dropped) != 3 {
		t.Fatalf("n %d err %v", n, err)
	}
	f.dropErr = errBoom
	if _, err := s.DeleteIndexes(context.Background(), "ceap-dev-"); !errors.Is(err, errBoom) {
		t.Fatalf("drop err %v", err)
	}
	f.listErr = errBoom
	if _, err := s.DeleteIndexes(context.Background(), "ceap-dev-"); !errors.Is(err, errBoom) {
		t.Fatalf("list err %v", err)
	}
}

type fakeItems struct {
	items map[string]map[string]ddbtypes.AttributeValue
	err   error
}

func (f *fakeItems) GetItem(_ context.Context, in *dynamodb.GetItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error) {
	key := in.Key["key"].(*ddbtypes.AttributeValueMemberS).Value
	return &dynamodb.GetItemOutput{Item: f.items[key]}, f.err
}

func (f *fakeItems) PutItem(_ context.Context, in *dynamodb.PutItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error) {
	f.items[in.Item["key"].(*ddbtypes.AttributeValueMemberS).Value] = in.Item
	return &dynamodb.PutItemOutput{}, f.err
}

func TestDynamoSourcesRoundTrip(t *testing.T) {
	f := &fakeItems{items: map[string]map[string]ddbtypes.AttributeValue{}}
	d := DynamoSources{Client: f, Table: "keys"}
	ctx := context.Background()
	want := SourceState{Index: "ceap-dev-x", SourceID: "85123A", ContentHash: "h", Passages: 2, EmbeddingModel: "m", DatasetVersion: 3, IndexedAt: time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)}
	if err := d.PutSource(ctx, want); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.items["src#ceap-dev-x#85123A"]; !ok {
		t.Fatalf("items %v", f.items)
	}
	got, ok, err := d.GetSource(ctx, "ceap-dev-x", "85123A")
	if err != nil || !ok || got != want {
		t.Fatalf("got %+v ok %v err %v", got, ok, err)
	}
	if _, ok, _ := d.GetSource(ctx, "ceap-dev-x", "other"); ok {
		t.Fatal("found a missing source")
	}
	f.err = errBoom
	if _, _, err := d.GetSource(ctx, "i", "s"); !errors.Is(err, errBoom) {
		t.Fatalf("get err %v", err)
	}
	if err := d.PutSource(ctx, want); !errors.Is(err, errBoom) {
		t.Fatalf("put err %v", err)
	}
}
