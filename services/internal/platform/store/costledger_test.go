package store

import (
	"context"
	"errors"
	"math"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/quannh0308/ceap/services/internal/platform/llm"
)

// ledgerTable runs the ADD and SET clauses the ledger writes, as DynamoDB does.
type ledgerTable struct {
	*memoryTable
	updates int
}

func (t *ledgerTable) UpdateItem(_ context.Context, in *dynamodb.UpdateItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.UpdateItemOutput, error) {
	if t.err != nil {
		return nil, t.err
	}
	t.updates++
	id := readKey(in.Key)
	item := t.items[id]
	if item == nil {
		item = map[string]types.AttributeValue{"pk": in.Key["pk"], "sk": in.Key["sk"]}
	}
	expr := *in.UpdateExpression
	add, set, _ := strings.Cut(strings.TrimPrefix(expr, "ADD "), " SET ")
	for _, part := range strings.Split(add, ", ") {
		name, value, _ := strings.Cut(part, " ")
		old, _ := item[in.ExpressionAttributeNames[name]].(*types.AttributeValueMemberN)
		sum := ledgerInt(in.ExpressionAttributeValues[value])
		if old != nil {
			n, _ := strconv.ParseInt(old.Value, 10, 64)
			sum += n
		}
		item[in.ExpressionAttributeNames[name]] = &types.AttributeValueMemberN{Value: strconv.FormatInt(sum, 10)}
	}
	for _, part := range strings.Split(set, ", ") {
		name, value, _ := strings.Cut(part, " = ")
		item[in.ExpressionAttributeNames[name]] = in.ExpressionAttributeValues[value]
	}
	t.items[id] = item
	return &dynamodb.UpdateItemOutput{}, nil
}

func (t *ledgerTable) GetItem(_ context.Context, in *dynamodb.GetItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error) {
	return &dynamodb.GetItemOutput{Item: t.items[readKey(in.Key)]}, nil
}

func (t *ledgerTable) Query(_ context.Context, in *dynamodb.QueryInput, _ ...func(*dynamodb.Options)) (*dynamodb.QueryOutput, error) {
	if t.err != nil {
		return nil, t.err
	}
	pk, from, to := readS(in.ExpressionAttributeValues, ":pk"), readS(in.ExpressionAttributeValues, ":from"), readS(in.ExpressionAttributeValues, ":to")
	var out []map[string]types.AttributeValue
	for _, item := range t.items {
		if sk := readS(item, "sk"); readS(item, "pk") == pk && sk >= from && sk <= to {
			out = append(out, item)
		}
	}
	return &dynamodb.QueryOutput{Items: out}, nil
}

func ledgerInt(v types.AttributeValue) int64 {
	n, _ := strconv.ParseInt(v.(*types.AttributeValueMemberN).Value, 10, 64)
	return n
}

func newTestLedger(t *testing.T) (*CostLedger, *ledgerTable) {
	t.Helper()
	db := &ledgerTable{memoryTable: newMemoryTable()}
	l := NewCostLedger(db, "t")
	l.now = func() time.Time { return time.Date(2026, 12, 19, 21, 5, 0, 0, time.UTC) }
	return l, db
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestTheLedgerAddsEachWriterOnTheFamilyDayAndTheStageTotal(t *testing.T) {
	l, db := newTestLedger(t)
	ctx := WithFamily(context.Background(), "nyc_yellow")
	day := l.now()
	if err := l.AddGlue(ctx, "nyc_yellow", day, 26768, 3.2729); err != nil {
		t.Fatal(err)
	}
	l.RecordScan(ctx, 10<<20)
	l.RecordModel(ctx, llm.Usage{Model: "us.anthropic.claude-sonnet-4-6", Family: "nyc_yellow", In: 2642, Out: 15})
	l.RecordModel(ctx, llm.Usage{Model: "us.anthropic.claude-sonnet-4-6", Family: "nyc_yellow", Failed: true})
	l.RecordModel(ctx, llm.Usage{Model: "amazon.titan-embed-text-v2:0", Family: "nyc_yellow", In: 1000, Embed: true})
	l.EstimateEmbed(ctx, "amazon.titan-embed-text-v2:0", 400)
	days, err := l.ReadDays(ctx, "nyc_yellow", day, day)
	if err != nil || len(days) != 1 {
		t.Fatalf("days %v err %v", days, err)
	}
	d := days[0]
	m := d.Models["us.anthropic.claude-sonnet-4-6"]
	if d.Day != "2026-12-19" || d.GlueDPUSeconds != 26768 || !near(d.GlueUSD, 3.2729) || d.AthenaBytes != 10<<20 {
		t.Fatalf("glue and athena %+v", d)
	}
	if m.In != 2642 || m.Out != 15 || m.Tries != 2 || m.Failed != 1 || !near(m.USD, 2642*0.003/1000+15*0.015/1000) {
		t.Fatalf("model %+v", m)
	}
	if d.EmbedTokens != 1100 || !near(d.EmbedUSD, 1100*0.00002/1000) || d.Writers[WriterBedrock] != 4 || d.Writers[WriterGlue] != 1 || d.Writers[WriterAthena] != 1 {
		t.Fatalf("embed and writers %+v", d)
	}
	all, err := l.ReadDays(ctx, CostAll, day, day)
	if err != nil || len(all) != 1 || !near(all[0].Total(), d.Total()) {
		t.Fatalf("stage total %v err %v", all, err)
	}
	if ttl := ledgerInt(db.items["COST#nyc_yellow|DAY#2026-12-19"]["ttl"]); ttl != time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC).Add(400*24*time.Hour).Unix() {
		t.Fatalf("ttl %d", ttl)
	}
}

func TestSpendThatNamesNoFamilyGoesToTheStageLine(t *testing.T) {
	l, db := newTestLedger(t)
	l.RecordScan(context.Background(), 10<<20)
	l.RecordModel(context.Background(), llm.Usage{Model: "no-such-model", In: 10})
	stage := db.items["COST#_stage|DAY#2026-12-19"]
	if ledgerInt(stage[athenaBytes]) != 10<<20 || ledgerInt(stage[athenaUSD]) != 47684 || ledgerInt(stage["bedrock.no-such-model.in"]) != 10 || ledgerInt(stage["bedrock.no-such-model.nanoUsd"]) != 0 {
		t.Fatalf("stage line %v", stage)
	}
}

func TestStorageIsReplacedOnARerunOfTheDayAndReachesTheStageTotal(t *testing.T) {
	l, _ := newTestLedger(t)
	ctx, day := context.Background(), l.now()
	for range 2 {
		if err := l.SetStorage(ctx, "nyc_yellow", day, map[string]StorageLine{"s3tables": {Bytes: 37_600_000_000, USD: 0.033}, "landing": {Bytes: 25_100_000_000, USD: 0.019}}); err != nil {
			t.Fatal(err)
		}
	}
	days, err := l.ReadDays(ctx, "nyc_yellow", day, day)
	if err != nil || len(days) != 1 || days[0].Storage["s3tables"].Bytes != 37_600_000_000 || !near(days[0].Total(), 0.052) || days[0].Writers[WriterSizes] != 2 {
		t.Fatalf("days %+v err %v", days, err)
	}
	all, _ := l.ReadDays(ctx, CostAll, day, day)
	if len(all) != 1 || !near(all[0].Total(), 0.052) || all[0].Storage["nyc_yellow.landing"].Bytes != 25_100_000_000 {
		t.Fatalf("stage total %+v", all)
	}
}

func TestTheMonthCheckIsStoredOnTheStageLine(t *testing.T) {
	l, db := newTestLedger(t)
	ctx := context.Background()
	if _, ok, err := l.ReadMonth(ctx, "2026-11"); ok || err != nil {
		t.Fatalf("empty month %v %v", ok, err)
	}
	c := MonthCheck{Month: "2026-11", LedgerUSD: 41.2, BillUSD: 55, Ratio: 0.749, State: "checked", Words: "CEAP's own records cover 75% of this stage's AWS bill last month.", TagKey: "ceap:stage", TagValue: "dev", DaysInBook: 30}
	if err := l.PutMonth(ctx, c); err != nil {
		t.Fatal(err)
	}
	got, ok, err := l.ReadMonth(ctx, "2026-11")
	if err != nil || !ok || got != c {
		t.Fatalf("month %+v %v %v", got, ok, err)
	}
	if _, ok := db.items["COST#_stage|MONTH#2026-11"]; !ok {
		t.Fatalf("items %v", db.items)
	}
}

func TestALedgerWriteThatFailsNeverFailsTheCaller(t *testing.T) {
	l, db := newTestLedger(t)
	db.err = errBoom
	l.RecordScan(context.Background(), 1)
	l.RecordModel(context.Background(), llm.Usage{Model: "anthropic.claude-haiku-4-5"})
	if err := l.AddGlue(context.Background(), "x", l.now(), 1, 1); !errors.Is(err, errBoom) {
		t.Fatalf("glue err %v", err)
	}
	if _, err := l.ReadDays(context.Background(), "x", l.now(), l.now()); !errors.Is(err, errBoom) {
		t.Fatalf("read err %v", err)
	}
}
