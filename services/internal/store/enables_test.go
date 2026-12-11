package store

import (
	"context"
	"errors"
	"slices"
	"sort"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/google/go-cmp/cmp"
	"pgregory.net/rapid"
)

type indexTable struct {
	items   map[string]map[string]types.AttributeValue
	updates []*dynamodb.UpdateItemInput
	err     error
	pages   int
}

func newIndexTable() *indexTable {
	return &indexTable{items: map[string]map[string]types.AttributeValue{}}
}

func (m *indexTable) PutItem(_ context.Context, in *dynamodb.PutItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error) {
	if m.err != nil {
		return nil, m.err
	}
	m.items[readKey(in.Item)] = in.Item
	return &dynamodb.PutItemOutput{}, nil
}

func (m *indexTable) DeleteItem(_ context.Context, in *dynamodb.DeleteItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.DeleteItemOutput, error) {
	if m.err != nil {
		return nil, m.err
	}
	old := m.items[readKey(in.Key)]
	delete(m.items, readKey(in.Key))
	return &dynamodb.DeleteItemOutput{Attributes: old}, nil
}

func (m *indexTable) Query(_ context.Context, in *dynamodb.QueryInput, _ ...func(*dynamodb.Options)) (*dynamodb.QueryOutput, error) {
	if m.err != nil {
		return nil, m.err
	}
	m.pages++
	field := "pk"
	if in.IndexName != nil {
		field = "gsi1pk"
	}
	pk := readS(in.ExpressionAttributeValues, ":pk")
	keys := []string{}
	for k, item := range m.items {
		if readS(item, field) == pk {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	out := &dynamodb.QueryOutput{}
	for _, k := range keys {
		out.Items = append(out.Items, m.items[k])
	}
	return out, nil
}

func (m *indexTable) GetItem(context.Context, *dynamodb.GetItemInput, ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error) {
	return &dynamodb.GetItemOutput{}, nil
}

func (m *indexTable) UpdateItem(_ context.Context, in *dynamodb.UpdateItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.UpdateItemOutput, error) {
	m.updates = append(m.updates, in)
	return &dynamodb.UpdateItemOutput{}, m.err
}

var enableTime = time.Date(2026, 12, 11, 8, 0, 0, 0, time.UTC)

func TestEnableListAndDisable(t *testing.T) {
	table := newIndexTable()
	s := NewEnables(table, "t")
	ctx := context.Background()
	for _, e := range []AppEnable{
		{ProgramID: "catalog-fill", AppID: "slack-ask", EnabledBy: "sub-1", EnabledAt: enableTime},
		{ProgramID: "review-request", AppID: "slack-ask", EnabledBy: "sub-1", EnabledAt: enableTime},
		{ProgramID: "catalog-fill", AppID: "catalog-fill", EnabledBy: "sub-2", EnabledAt: enableTime},
	} {
		if err := s.PutAppEnable(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	apps, err := s.ListProgramApps(ctx, "catalog-fill")
	if err != nil || len(apps) != 2 || apps[0].AppID != "catalog-fill" || apps[0].EnabledBy != "sub-2" {
		t.Fatalf("apps %v err %v", apps, err)
	}
	programs, err := s.ListAppPrograms(ctx, "slack-ask")
	got := []string{}
	for _, p := range programs {
		got = append(got, p.ProgramID)
	}
	if err != nil || !cmp.Equal(got, []string{"catalog-fill", "review-request"}) {
		t.Fatalf("programs %v err %v", got, err)
	}
	if found, err := s.DeleteAppEnable(ctx, "catalog-fill", "slack-ask"); !found || err != nil {
		t.Fatalf("found %v err %v", found, err)
	}
	if found, err := s.DeleteAppEnable(ctx, "catalog-fill", "slack-ask"); found || err != nil {
		t.Fatalf("second delete found %v err %v", found, err)
	}
}

func TestEnableStoreErrors(t *testing.T) {
	table := newIndexTable()
	table.err = errors.New("boom")
	s := NewEnables(table, "t")
	ctx := context.Background()
	if err := s.PutAppEnable(ctx, AppEnable{ProgramID: "p", AppID: "a"}); err == nil {
		t.Fatal("want put error")
	}
	if _, err := s.DeleteAppEnable(ctx, "p", "a"); err == nil {
		t.Fatal("want delete error")
	}
	if _, err := s.ListProgramApps(ctx, "p"); err == nil {
		t.Fatal("want list error")
	}
	if _, err := s.ListAppPrograms(ctx, "a"); err == nil {
		t.Fatal("want index error")
	}
}

func TestDisablingEveryListedProgramLeavesNoEnable(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		table := newIndexTable()
		s := NewEnables(table, "t")
		ctx := context.Background()
		pairs := rapid.SliceOf(rapid.SampledFrom([]string{"p1|a1", "p1|a2", "p2|a1", "p3|a1", "p3|a2"})).Draw(t, "pairs")
		for _, pair := range pairs {
			if err := s.PutAppEnable(ctx, AppEnable{ProgramID: pair[:2], AppID: pair[3:], EnabledAt: enableTime}); err != nil {
				t.Fatal(err)
			}
		}
		disableEverywhere(t, s, "a1")
		for _, p := range []string{"p1", "p2", "p3"} {
			apps, _ := s.ListProgramApps(ctx, p)
			if slices.ContainsFunc(apps, func(e AppEnable) bool { return e.AppID == "a1" }) {
				t.Fatalf("program %s still enables a1", p)
			}
		}
	})
}

func disableEverywhere(t *rapid.T, s *Enables, appID string) {
	listed, err := s.ListAppPrograms(context.Background(), appID)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range listed {
		if _, err := s.DeleteAppEnable(context.Background(), e.ProgramID, appID); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAuditEntryKeysSortByTime(t *testing.T) {
	table := newIndexTable()
	a := NewAudit(table, "t", "dev")
	err := a.WriteAuditEntry(context.Background(), AuditEntry{ID: "x1", Actor: "sub-1", Action: "install", Target: "app:catalog-fill", At: enableTime})
	if err != nil {
		t.Fatal(err)
	}
	item := table.items["AUDIT#dev|AT#2026-12-11T08:00:00Z#x1"]
	if readS(item, "action") != "install" || readS(item, "target") != "app:catalog-fill" {
		t.Fatalf("items %v", table.items)
	}
	if AuditSortKey(enableTime, "b") >= AuditSortKey(enableTime.Add(time.Second), "a") {
		t.Fatal("audit keys must sort by time first")
	}
	table.err = errors.New("boom")
	if err := a.WriteAuditEntry(context.Background(), AuditEntry{ID: "x2"}); err == nil {
		t.Fatal("want write error")
	}
}

func TestSetInstallConfig(t *testing.T) {
	table := newIndexTable()
	s := NewApps(table, "t", "dev")
	if err := s.SetInstallConfig(context.Background(), "slack-ask", map[string]string{"channel": "#ops"}, []string{"bot_token"}); err != nil {
		t.Fatal(err)
	}
	in := table.updates[0]
	if readS(in.Key, "pk") != "INSTALL#dev" || readS(in.Key, "sk") != "APP#slack-ask" || *in.ConditionExpression != "attribute_exists(pk)" {
		t.Fatalf("update %v", in)
	}
	c, _ := in.ExpressionAttributeValues[":c"].(*types.AttributeValueMemberM)
	if c == nil || readS(c.Value, "channel") != "#ops" {
		t.Fatalf("config %v", in.ExpressionAttributeValues)
	}
	table.err = &types.ConditionalCheckFailedException{}
	if err := s.SetInstallConfig(context.Background(), "slack-ask", nil, nil); !errors.Is(err, ErrAppNotInstalled) {
		t.Fatalf("err %v", err)
	}
	table.err = errors.New("boom")
	if err := s.SetInstallConfig(context.Background(), "slack-ask", nil, nil); err == nil || errors.Is(err, ErrAppNotInstalled) {
		t.Fatalf("err %v", err)
	}
}

func TestListAppConnectorsReadsTheIndex(t *testing.T) {
	table := newIndexTable()
	s := NewConnectors(table, "t")
	ctx := context.Background()
	link := sampleLink()
	if err := s.PutConnector(ctx, link); err != nil {
		t.Fatal(err)
	}
	other := sampleLink()
	other.AppID, other.DatasetID = "another-app", "trips"
	if err := s.PutConnector(ctx, other); err != nil {
		t.Fatal(err)
	}
	links, err := s.ListAppConnectors(ctx, link.AppID)
	if err != nil || len(links) != 1 || links[0].DatasetID != "online_retail" || links[0].ScheduleName != link.ScheduleName {
		t.Fatalf("links %v err %v", links, err)
	}
	table.err = errors.New("boom")
	if _, err := s.ListAppConnectors(ctx, link.AppID); err == nil {
		t.Fatal("want error")
	}
}
