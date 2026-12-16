package store

import (
	"context"
	"errors"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/google/go-cmp/cmp"
	"pgregory.net/rapid"
)

type memoryTable struct {
	items  map[string]map[string]types.AttributeValue
	err    error
	update *dynamodb.UpdateItemInput
}

func newMemoryTable() *memoryTable {
	return &memoryTable{items: map[string]map[string]types.AttributeValue{}}
}

func readKey(item map[string]types.AttributeValue) string {
	return readS(item, "pk") + "|" + readS(item, "sk")
}

func (m *memoryTable) PutItem(_ context.Context, in *dynamodb.PutItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error) {
	if m.err != nil {
		return nil, m.err
	}
	if _, ok := m.items[readKey(in.Item)]; ok && in.ConditionExpression != nil {
		return nil, &types.ConditionalCheckFailedException{}
	}
	m.items[readKey(in.Item)] = in.Item
	return &dynamodb.PutItemOutput{}, nil
}

func (m *memoryTable) DeleteItem(_ context.Context, in *dynamodb.DeleteItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.DeleteItemOutput, error) {
	if m.err != nil {
		return nil, m.err
	}
	if _, ok := m.items[readKey(in.Key)]; !ok {
		return nil, &types.ConditionalCheckFailedException{}
	}
	delete(m.items, readKey(in.Key))
	return &dynamodb.DeleteItemOutput{}, nil
}

func (m *memoryTable) Query(_ context.Context, in *dynamodb.QueryInput, _ ...func(*dynamodb.Options)) (*dynamodb.QueryOutput, error) {
	if m.err != nil {
		return nil, m.err
	}
	pk := readS(in.ExpressionAttributeValues, ":pk")
	var keys []string
	for k := range m.items {
		if strings.HasPrefix(k, pk+"|") {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	if in.ScanIndexForward != nil && !*in.ScanIndexForward {
		sort.Sort(sort.Reverse(sort.StringSlice(keys)))
	}
	if in.Limit != nil && len(keys) > int(*in.Limit) {
		keys = keys[:*in.Limit]
	}
	out := &dynamodb.QueryOutput{}
	for _, k := range keys {
		out.Items = append(out.Items, m.items[k])
	}
	return out, nil
}

func (m *memoryTable) GetItem(context.Context, *dynamodb.GetItemInput, ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error) {
	return &dynamodb.GetItemOutput{}, nil
}

func (m *memoryTable) UpdateItem(_ context.Context, in *dynamodb.UpdateItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.UpdateItemOutput, error) {
	if m.err != nil {
		return nil, m.err
	}
	m.update = in
	return &dynamodb.UpdateItemOutput{}, nil
}

func TestRecordAppVersionAddsAVersionOnlyWhenTheHashChanges(t *testing.T) {
	db := newMemoryTable()
	s := NewApps(db, "t", "dev")
	ctx := context.Background()
	first := AppVersion{AppID: "catalog-fill", Version: "1.0.0", Hash: HashManifest([]byte("a")), ManifestYAML: "a"}
	for _, want := range []int{1, 1} {
		if n, err := s.RecordAppVersion(ctx, first); err != nil || n != want {
			t.Fatalf("n %d err %v", n, err)
		}
	}
	second := first
	second.Hash, second.Version = HashManifest([]byte("b")), "1.1.0"
	if n, err := s.RecordAppVersion(ctx, second); err != nil || n != 2 {
		t.Fatalf("n %d err %v", n, err)
	}
	if _, ok := db.items["APP#catalog-fill|VERSION#000002"]; !ok {
		t.Fatalf("items %v", db.items)
	}
}

func TestInstallLifecycle(t *testing.T) {
	db := newMemoryTable()
	s := NewApps(db, "t", "dev")
	ctx := context.Background()
	in := Install{AppID: "catalog-fill", Registry: 1, Version: "1.0.0", InstalledBy: "sub", InstalledAt: time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)}
	if err := s.PutInstall(ctx, in); err != nil {
		t.Fatal(err)
	}
	if _, ok := db.items["INSTALL#dev|APP#catalog-fill"]; !ok {
		t.Fatalf("items %v", db.items)
	}
	if err := s.PutInstall(ctx, in); !errors.Is(err, ErrAppInstalled) {
		t.Fatalf("err %v", err)
	}
	got, err := s.ListInstalls(ctx)
	if err != nil || len(got) != 1 || !cmp.Equal(got[0], in) {
		t.Fatalf("installs %+v err %v", got, err)
	}
	if err := s.DeleteInstall(ctx, "catalog-fill"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteInstall(ctx, "catalog-fill"); !errors.Is(err, ErrAppNotInstalled) {
		t.Fatalf("err %v", err)
	}
}

func TestAppStoreErrors(t *testing.T) {
	db := newMemoryTable()
	db.err = errBoom
	s := NewApps(db, "t", "dev")
	ctx := context.Background()
	if _, err := s.RecordAppVersion(ctx, AppVersion{AppID: "a"}); !errors.Is(err, errBoom) {
		t.Fatalf("record err %v", err)
	}
	if err := s.PutInstall(ctx, Install{AppID: "a"}); !errors.Is(err, errBoom) {
		t.Fatalf("install err %v", err)
	}
	if err := s.DeleteInstall(ctx, "a"); !errors.Is(err, errBoom) {
		t.Fatalf("delete err %v", err)
	}
	if _, err := s.ListInstalls(ctx); !errors.Is(err, errBoom) {
		t.Fatalf("list err %v", err)
	}
}

func TestRecordedVersionsOnlyGrow(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		s := NewApps(newMemoryTable(), "t", "dev")
		hashes := rapid.SliceOfN(rapid.SampledFrom([]string{"a", "b", "c"}), 1, 20).Draw(t, "hashes")
		last, lastHash := 0, ""
		for _, h := range hashes {
			n, err := s.RecordAppVersion(context.Background(), AppVersion{AppID: "x", Hash: h})
			if err != nil {
				t.Fatal(err)
			}
			want := last
			if h != lastHash {
				want = last + 1
			}
			if n != want {
				t.Fatalf("hash %s: version %d, want %d", h, n, want)
			}
			last, lastHash = n, h
		}
	})
}

func TestForgetAndMarkInstall(t *testing.T) {
	db := newMemoryTable()
	s := NewApps(db, "t", "dev")
	ctx := context.Background()
	_ = s.PutInstall(ctx, Install{AppID: "a"})
	if err := s.ForgetInstall(ctx, "a"); err != nil || len(db.items) != 0 {
		t.Fatalf("forget %v items %v", err, db.items)
	}
	if err := s.MarkInstall(ctx, "a", "failed", "createStack", "no role"); err != nil {
		t.Fatal(err)
	}
	db.err = errBoom
	if err := s.ForgetInstall(ctx, "a"); !errors.Is(err, errBoom) {
		t.Fatalf("forget err %v", err)
	}
	if err := s.MarkInstall(ctx, "a", "failed", "", ""); !errors.Is(err, errBoom) {
		t.Fatalf("mark err %v", err)
	}
	if err := s.MarkInstalled(ctx, "a", "CREATE_COMPLETE"); !errors.Is(err, errBoom) {
		t.Fatalf("mark installed err %v", err)
	}
}

func TestMarkInstalledWritesTheStackStatus(t *testing.T) {
	db := newMemoryTable()
	s := NewApps(db, "t", "dev")
	if err := s.MarkInstalled(context.Background(), "a", "CREATE_COMPLETE"); err != nil {
		t.Fatal(err)
	}
	values := db.update.ExpressionAttributeValues
	status, _ := values[":s"].(*types.AttributeValueMemberS)
	stack, _ := values[":ss"].(*types.AttributeValueMemberS)
	if !strings.Contains(*db.update.UpdateExpression, "stackStatus = :ss") || status.Value != "installed" || stack.Value != "CREATE_COMPLETE" {
		t.Fatalf("update %s values %v", *db.update.UpdateExpression, values)
	}
}
