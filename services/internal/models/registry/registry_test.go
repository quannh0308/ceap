package registry

import (
	"context"
	"errors"
	"sort"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"pgregory.net/rapid"
)

type fakeDB struct {
	items map[string]map[string]types.AttributeValue
	err   error
}

func keyOf(pk, sk string) string { return pk + "|" + sk }

func (f *fakeDB) put(t *testing.T, name, sk string, v any) {
	item, err := attributevalue.MarshalMap(v)
	if err != nil {
		t.Fatal(err)
	}
	f.items[keyOf(Key(name), sk)] = item
}

func (f *fakeDB) GetItem(_ context.Context, in *dynamodb.GetItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error) {
	pk := in.Key["pk"].(*types.AttributeValueMemberS).Value
	sk := in.Key["sk"].(*types.AttributeValueMemberS).Value
	return &dynamodb.GetItemOutput{Item: f.items[keyOf(pk, sk)]}, f.err
}

func (f *fakeDB) Query(_ context.Context, in *dynamodb.QueryInput, _ ...func(*dynamodb.Options)) (*dynamodb.QueryOutput, error) {
	pk := in.ExpressionAttributeValues[":pk"].(*types.AttributeValueMemberS).Value
	var keys []string
	for k := range f.items {
		if strings.HasPrefix(k, pk+"|VERSION#") {
			keys = append(keys, k)
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(keys)))
	out := &dynamodb.QueryOutput{}
	for _, k := range keys[:min(len(keys), int(*in.Limit))] {
		out.Items = append(out.Items, f.items[k])
	}
	return out, f.err
}

func seed(t *testing.T) *fakeDB {
	db := &fakeDB{items: map[string]map[string]types.AttributeValue{}}
	for n, status := range []string{StatusRetired, StatusChampion, StatusRejected} {
		db.put(t, "response-propensity", VersionKey(n+1), Version{Version: n + 1, Program: "review-request", Status: status, Metrics: Metrics{K: 20, GainAtBudget: 0.1}})
	}
	db.put(t, "response-propensity", ChampionKey, pointerItem{Version: 2})
	return db
}

func TestDescribeModel(t *testing.T) {
	cases := []struct {
		name, model  string
		wantErr      error
		wantChampion int
		wantVersions int
	}{
		{"known", "response-propensity", nil, 2, 3},
		{"unknown", "ghost", ErrModelNotFound, 0, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			view, err := DescribeModel(context.Background(), NewRegistry(seed(t), "state"), tc.model)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v", err)
			}
			if tc.wantErr != nil {
				return
			}
			if view.Champion == nil || view.Champion.Version != tc.wantChampion || len(view.Versions) != tc.wantVersions || view.Versions[0].Version != 3 {
				t.Fatalf("view = %+v", view)
			}
		})
	}
}

func TestDescribeModelWithoutChampion(t *testing.T) {
	db := seed(t)
	delete(db.items, keyOf(Key("response-propensity"), ChampionKey))
	view, err := DescribeModel(context.Background(), NewRegistry(db, "state"), "response-propensity")
	if err != nil || view.Champion != nil {
		t.Fatalf("view %+v err %v", view, err)
	}
}

func TestRegistryWrapsStoreErrors(t *testing.T) {
	db := seed(t)
	db.err = errors.New("boom")
	r := NewRegistry(db, "state")
	if _, err := DescribeModel(context.Background(), r, "response-propensity"); err == nil {
		t.Fatal("want an error")
	}
	if _, _, err := r.GetChampion(context.Background(), "response-propensity"); err == nil {
		t.Fatal("want an error")
	}
	if _, err := r.OwnerOfModel(context.Background(), "response-propensity"); err == nil {
		t.Fatal("want an error")
	}
}

func TestOwnerOfModel(t *testing.T) {
	r := NewRegistry(seed(t), "state")
	got, err := r.OwnerOfModel(context.Background(), "response-propensity")
	if err != nil || got != "review-request" {
		t.Fatalf("owner %q err %v", got, err)
	}
	if got, _ := r.OwnerOfModel(context.Background(), "ghost"); got != "" {
		t.Fatalf("owner %q", got)
	}
}

func applyPromotions(t *rapid.T) (map[int]Version, *Version) {
	versions := map[int]Version{}
	var pointer *Version
	for n := 1; n <= rapid.IntRange(1, 12).Draw(t, "runs"); n++ {
		decision := rapid.SampledFrom([]string{StatusChampion, StatusRejected}).Draw(t, "decision")
		writes := PlanPromotion(pointer, Version{Version: n, Status: StatusCandidate}, decision)
		for i := range writes {
			versions[writes[i].Version] = writes[i]
			if writes[i].Status == StatusChampion {
				pointer = &writes[i]
			}
		}
	}
	return versions, pointer
}

func TestAtMostOneChampionAfterAnyPromotions(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		versions, pointer := applyPromotions(t)
		var champions []int
		for n := range versions {
			if versions[n].Status == StatusChampion {
				champions = append(champions, n)
			}
		}
		switch {
		case len(champions) > 1:
			t.Fatalf("champions = %v", champions)
		case len(champions) == 1 && (pointer == nil || pointer.Version != champions[0]):
			t.Fatalf("pointer %v does not name champion %v", pointer, champions)
		case len(champions) == 0 && pointer != nil:
			t.Fatalf("pointer %v names no champion", pointer)
		}
	})
}

func TestMetricsReadBothStoredShapes(t *testing.T) {
	asString := map[string]types.AttributeValue{"metrics": &types.AttributeValueMemberS{Value: `{"auc": 0.721, "examples": 98673}`}}
	asMap := map[string]types.AttributeValue{"metrics": &types.AttributeValueMemberM{Value: map[string]types.AttributeValue{"auc": &types.AttributeValueMemberN{Value: "0.7"}, "k": &types.AttributeValueMemberN{Value: "3"}}}}
	var a, b Version
	if err := attributevalue.UnmarshalMap(asString, &a); err != nil || a.Metrics.AUC != 0.721 {
		t.Fatalf("string metrics: %v %+v", err, a.Metrics)
	}
	if err := attributevalue.UnmarshalMap(asMap, &b); err != nil || b.Metrics.AUC != 0.7 || b.Metrics.K != 3 {
		t.Fatalf("map metrics: %v %+v", err, b.Metrics)
	}
}
