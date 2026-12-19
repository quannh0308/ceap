package built

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/platform/access"
	"github.com/quannh0308/ceap/services/internal/understand/writeup"
)

type fakeDB struct {
	counts map[string][]int32
	pks    []string
	fail   bool
}

func (f *fakeDB) Query(_ context.Context, in *dynamodb.QueryInput, _ ...func(*dynamodb.Options)) (*dynamodb.QueryOutput, error) {
	if f.fail {
		return nil, errors.New("throttled")
	}
	if in.Select != types.SelectCount {
		return nil, errors.New("not a count query")
	}
	pk := in.ExpressionAttributeValues[":pk"].(*types.AttributeValueMemberS).Value
	f.pks = append(f.pks, pk)
	pages := f.counts[pk]
	page := 0
	if in.ExclusiveStartKey != nil {
		page = 1
	}
	out := &dynamodb.QueryOutput{}
	if page < len(pages) {
		out.Count = pages[page]
	}
	if page+1 < len(pages) {
		out.LastEvaluatedKey = map[string]types.AttributeValue{"pk": &types.AttributeValueMemberS{Value: pk}}
	}
	return out, nil
}

var nycFamily = Family{ID: "nyc_yellow", Datasets: []Dataset{{ID: "nyc_yellow", Version: 2, Nouns: Nouns{Row: "ride", Entity: "zone"}}}}

func TestStateCountersCountFromTheOwnersKeys(t *testing.T) {
	db := &fakeDB{counts: map[string][]int32{
		"MODELRUN#nyc_yellow":       {20, 8},
		"FINDING#nyc_yellow#000001": {10},
		"FINDING#nyc_yellow#000002": {18},
		"MODELPAGE#nyc_yellow":      {12},
		"ASK#nyc_yellow":            {215},
	}}
	var got []writeup.Count
	for _, c := range StateCounters(db, "state") {
		n, err := c.Count(t.Context(), nycFamily)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, n)
	}
	want := []writeup.Count{
		{Kind: CountModelRuns, Words: "model runs", N: 28},
		{Kind: CountChecks, Words: "checks", N: 28},
		{Kind: CountModelPages, Words: "model pages", N: 12},
		{Kind: CountAnswers, Words: "answers you asked for", N: 215, History: true},
	}
	if !slices.Equal(got, want) {
		t.Errorf("counts %+v", got)
	}
	db.fail = true
	if _, err := StateCounters(db, "state")[0].Count(t.Context(), nycFamily); err == nil {
		t.Error("a failed count gave a number")
	}
}

type fakeBlobs struct {
	items map[string][]byte
	puts  int
	fail  bool
}

func (f *fakeBlobs) GetBlob(_ context.Context, pk, sk string) (body []byte, found bool, err error) {
	if f.fail {
		return nil, false, errors.New("down")
	}
	body, found = f.items[pk+"|"+sk]
	return body, found, nil
}

func (f *fakeBlobs) PutBlob(_ context.Context, pk, sk string, body []byte, _ time.Time) error {
	if f.items == nil {
		f.items = map[string][]byte{}
	}
	f.items[pk+"|"+sk] = body
	f.puts++
	return nil
}

func TestKnowledgeCounterReadsTheIndex(t *testing.T) {
	b := &fakeBlobs{items: map[string][]byte{"KB#nyc_yellow|INDEX": []byte(`{"ids":["a","b","c"],"versions":[2]}`)}}
	c, err := KnowledgeCounter{Blobs: b}.Count(t.Context(), nycFamily)
	if err != nil || c.N != 3 || c.Kind != CountKnowledge {
		t.Errorf("count %+v, %v", c, err)
	}
	none, err := KnowledgeCounter{Blobs: b}.Count(t.Context(), Family{ID: "other"})
	if err != nil || none.N != 0 {
		t.Errorf("no index counted %+v, %v", none, err)
	}
	b.items["KB#bad|INDEX"] = []byte("{")
	if _, err := (KnowledgeCounter{Blobs: b}).Count(t.Context(), Family{ID: "bad"}); err == nil {
		t.Error("a broken index counted")
	}
}

type fakePrograms struct {
	list []program.Version
	err  error
}

func (f fakePrograms) ListPrograms(context.Context, access.Reach) ([]program.Version, error) {
	return f.list, f.err
}

func TestProgramCounterKeepsTheFamilysDatasets(t *testing.T) {
	p := fakePrograms{list: []program.Version{{ID: "a", DatasetID: "nyc_yellow"}, {ID: "b", DatasetID: "olist_orders_full"}, {ID: "c", DatasetID: "nyc_yellow"}}}
	c, err := ProgramCounter{Programs: p}.Count(t.Context(), nycFamily)
	if err != nil || c.N != 2 {
		t.Errorf("count %+v, %v", c, err)
	}
	if _, err := (ProgramCounter{Programs: fakePrograms{err: errors.New("x")}}).Count(t.Context(), nycFamily); err == nil {
		t.Error("a failed list counted")
	}
}

func TestKeyCounterWithNoKeysCountsZero(t *testing.T) {
	k := KeyCounter{DB: &fakeDB{}, Table: "t", Kind: "k", Words: "w", Keys: func(Family) []string { return nil }}
	c, err := k.Count(t.Context(), nycFamily)
	if err != nil || c.N != 0 {
		t.Errorf("count %+v, %v", c, err)
	}
}
