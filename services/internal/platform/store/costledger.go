package store

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/quannh0308/ceap/services/internal/platform/llm"
	"github.com/quannh0308/ceap/services/internal/platform/prices"
)

// The cost ledger keeps one item per family and UTC day, COST#<family> / DAY#<yyyy-mm-dd>. Every writer adds with one
// UpdateItem ADD, and adds the same numbers to COST#_all, so the stage's month total is 31 reads. Spend that names no
// family goes to COST#_stage. USD is kept in nano-USD so that many small Bedrock tries add up exactly.
const (
	CostPrefix      = "COST#"
	CostStage       = "_stage"
	CostAll         = "_all"
	costDayPrefix   = "DAY#"
	costMonthPrefix = "MONTH#"
	costTTL         = 400 * 24 * time.Hour
	nanoPerUSD      = 1e9
	charsPerToken   = 4

	glueSeconds  = "glueDpuSeconds"
	glueUSD      = "glueNanoUsd"
	athenaBytes  = "athenaBytes"
	athenaUSD    = "athenaNanoUsd"
	embedTokens  = "embedTokens"
	embedUSD     = "embedNanoUsd"
	bedrockPart  = "bedrock."
	storagePart  = "storage."
	writersPart  = "writers."
	tokensIn     = "in"
	tokensOut    = "out"
	modelUSD     = "nanoUsd"
	modelTries   = "tries"
	modelFailed  = "failed"
	storageBytes = "bytes"

	WriterGlue    = "glue"
	WriterAthena  = "athena"
	WriterBedrock = "bedrock"
	WriterSizes   = "sizes"
)

// CostLedger writes and reads the cost ledger.
type CostLedger struct {
	client DynamoAPI
	table  string
	now    func() time.Time
	log    *slog.Logger
}

// NewCostLedger keeps the ledger in the state table.
func NewCostLedger(client DynamoAPI, table string) *CostLedger {
	return &CostLedger{client: client, table: table, now: time.Now, log: slog.Default()}
}

// ModelSpend is one model's tries on one day.
type ModelSpend struct {
	In, Out, Tries, Failed int64
	USD                    float64
}

// StorageLine is one store's size on one day and its cost a day at the standard rate.
type StorageLine struct {
	Bytes int64
	USD   float64
}

// CostDay is one family's spend on one UTC day.
type CostDay struct {
	Day            string
	GlueDPUSeconds float64
	GlueUSD        float64
	AthenaBytes    int64
	AthenaUSD      float64
	Models         map[string]ModelSpend
	EmbedTokens    int64
	EmbedUSD       float64
	Storage        map[string]StorageLine
	Writers        map[string]int64
}

// Total is the day's spend over every part.
func (d CostDay) Total() float64 {
	t := d.GlueUSD + d.AthenaUSD + d.EmbedUSD
	for _, m := range d.Models {
		t += m.USD
	}
	for _, s := range d.Storage {
		t += s.USD
	}
	return t
}

func ledgerKey(family, sk string) map[string]types.AttributeValue {
	return map[string]types.AttributeValue{
		"pk": &types.AttributeValueMemberS{Value: CostPrefix + family},
		"sk": &types.AttributeValueMemberS{Value: sk},
	}
}

func dayOf(t time.Time) string { return t.UTC().Format(spendDay) }

func nano(usd float64) int64 { return int64(math.Round(usd * nanoPerUSD)) }

func ledgerFamily(family string) string {
	if family == "" {
		return CostStage
	}
	return family
}

// add adds each number to the family's day and to the stage's total day.
func (l *CostLedger) add(ctx context.Context, family string, at time.Time, adds map[string]int64) error {
	names, values := map[string]string{"#ttl": "ttl"}, map[string]types.AttributeValue{}
	parts := make([]string, 0, len(adds))
	keys := make([]string, 0, len(adds))
	for k := range adds {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for i, k := range keys {
		n, v := "#a"+strconv.Itoa(i), ":a"+strconv.Itoa(i)
		names[n], values[v] = k, &types.AttributeValueMemberN{Value: strconv.FormatInt(adds[k], 10)}
		parts = append(parts, n+" "+v)
	}
	values[":ttl"] = &types.AttributeValueMemberN{Value: strconv.FormatInt(at.UTC().Truncate(24*time.Hour).Add(costTTL).Unix(), 10)}
	expr := "ADD " + strings.Join(parts, ", ") + " SET #ttl = :ttl"
	for _, pk := range []string{ledgerFamily(family), CostAll} {
		_, err := l.client.UpdateItem(ctx, &dynamodb.UpdateItemInput{TableName: aws.String(l.table), Key: ledgerKey(pk, costDayPrefix+dayOf(at)),
			UpdateExpression: aws.String(expr), ExpressionAttributeNames: names, ExpressionAttributeValues: values})
		if err != nil {
			return fmt.Errorf("add cost of %s: %w", pk, err)
		}
	}
	return nil
}

// AddGlue adds one finished Glue run: its DPU-seconds and its cost at the run's class rate.
func (l *CostLedger) AddGlue(ctx context.Context, family string, at time.Time, dpuSeconds, usd float64) error {
	return l.add(ctx, family, at, map[string]int64{glueSeconds: int64(math.Round(dpuSeconds)), glueUSD: nano(usd), writersPart + WriterGlue: 1})
}

// RecordScan adds one finished Athena query's billed bytes for the family its context works for; a failed write is
// logged, never returned, so a query never fails on its ledger line.
func (l *CostLedger) RecordScan(ctx context.Context, billed int64) {
	err := l.add(ctx, FamilyOf(ctx), l.now(), map[string]int64{athenaBytes: billed, athenaUSD: nano(prices.AthenaUSD(billed)), writersPart + WriterAthena: 1})
	if err != nil {
		l.log.WarnContext(ctx, "the cost ledger missed an Athena query", "bytes", billed, "error", err)
	}
}

// RecordModel adds one Bedrock try, failed tries included. A model with no price adds its tokens at 0 USD and logs it.
func (l *CostLedger) RecordModel(ctx context.Context, u llm.Usage) {
	if err := l.add(ctx, u.Family, l.now(), l.modelAdds(ctx, u)); err != nil {
		l.log.WarnContext(ctx, "the cost ledger missed a Bedrock try", "model", u.Model, "error", err)
	}
}

func (l *CostLedger) modelAdds(ctx context.Context, u llm.Usage) map[string]int64 {
	usd := 0.0
	if p, err := prices.Price(u.Model); err != nil {
		l.log.WarnContext(ctx, "a Bedrock try has no price", "model", u.Model, "error", err)
	} else {
		usd = p.USD(u.In, u.Out)
	}
	adds := map[string]int64{writersPart + WriterBedrock: 1}
	if u.Embed {
		adds[embedTokens], adds[embedUSD] = int64(u.In), nano(usd)
		return adds
	}
	m := bedrockPart + u.Model + "."
	adds[m+tokensIn], adds[m+tokensOut], adds[m+modelUSD], adds[m+modelTries] = int64(u.In), int64(u.Out), nano(usd), 1
	if u.Failed {
		adds[m+modelFailed] = 1
	}
	return adds
}

// EstimateEmbed adds an embedding Bedrock makes for CEAP and does not count, such as the knowledge base's own
// embedding of entries and queries: 4 characters a token, shown as rough.
func (l *CostLedger) EstimateEmbed(ctx context.Context, model string, chars int) {
	l.RecordModel(ctx, llm.Usage{Model: model, Family: FamilyOf(ctx), In: chars / charsPerToken, Embed: true})
}

// SetStorage writes the family's sizes of the day, once a day: each store's bytes and its cost a day. The stage's
// total day holds the same lines under the family's name, so a rerun of the day replaces its lines on both items.
func (l *CostLedger) SetStorage(ctx context.Context, family string, at time.Time, lines map[string]StorageLine) error {
	family = ledgerFamily(family)
	for pk, prefix := range map[string]string{family: storagePart, CostAll: storagePart + family + "."} {
		names, values, sets := storageSets(prefix, lines)
		values[":ttl"] = &types.AttributeValueMemberN{Value: strconv.FormatInt(at.UTC().Truncate(24*time.Hour).Add(costTTL).Unix(), 10)}
		_, err := l.client.UpdateItem(ctx, &dynamodb.UpdateItemInput{TableName: aws.String(l.table), Key: ledgerKey(pk, costDayPrefix+dayOf(at)),
			UpdateExpression: aws.String("ADD #w :one SET " + strings.Join(sets, ", ")), ExpressionAttributeNames: names, ExpressionAttributeValues: values})
		if err != nil {
			return fmt.Errorf("write the sizes of %s: %w", family, err)
		}
	}
	return nil
}

func storageSets(prefix string, lines map[string]StorageLine) (names map[string]string, values map[string]types.AttributeValue, sets []string) {
	names = map[string]string{"#ttl": "ttl", "#w": writersPart + WriterSizes}
	values = map[string]types.AttributeValue{":one": &types.AttributeValueMemberN{Value: "1"}}
	sets = []string{"#ttl = :ttl"}
	stores := make([]string, 0, len(lines))
	for s := range lines {
		stores = append(stores, s)
	}
	sort.Strings(stores)
	for i, s := range stores {
		b, u := "b"+strconv.Itoa(i), "u"+strconv.Itoa(i)
		names["#"+b], names["#"+u] = prefix+s+"."+storageBytes, prefix+s+"."+modelUSD
		values[":"+b] = &types.AttributeValueMemberN{Value: strconv.FormatInt(lines[s].Bytes, 10)}
		values[":"+u] = &types.AttributeValueMemberN{Value: strconv.FormatInt(nano(lines[s].USD), 10)}
		sets = append(sets, "#"+b+" = :"+b, "#"+u+" = :"+u)
	}
	return names, values, sets
}

// ReadDays reads a family's days from the first to the last day, both included, oldest first.
func (l *CostLedger) ReadDays(ctx context.Context, family string, first, last time.Time) ([]CostDay, error) {
	in := &dynamodb.QueryInput{TableName: aws.String(l.table), KeyConditionExpression: aws.String("pk = :pk AND sk BETWEEN :from AND :to"),
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":pk": &types.AttributeValueMemberS{Value: CostPrefix + ledgerFamily(family)}, ":from": &types.AttributeValueMemberS{Value: costDayPrefix + dayOf(first)},
			":to": &types.AttributeValueMemberS{Value: costDayPrefix + dayOf(last)},
		}}
	var days []CostDay
	for {
		out, err := l.client.Query(ctx, in)
		if err != nil {
			return nil, fmt.Errorf("read the cost of %s: %w", family, err)
		}
		for _, item := range out.Items {
			days = append(days, readCostDay(item))
		}
		if in.ExclusiveStartKey = out.LastEvaluatedKey; len(out.LastEvaluatedKey) == 0 {
			return days, nil
		}
	}
}

func readCostDay(item map[string]types.AttributeValue) CostDay {
	sk, _ := item["sk"].(*types.AttributeValueMemberS)
	d := CostDay{Models: map[string]ModelSpend{}, Storage: map[string]StorageLine{}, Writers: map[string]int64{}}
	if sk != nil {
		d.Day = strings.TrimPrefix(sk.Value, costDayPrefix)
	}
	for name, v := range item {
		if n, ok := v.(*types.AttributeValueMemberN); ok {
			d.readNumber(name, n.Value)
		}
	}
	return d
}

func (d *CostDay) readNumber(name, raw string) {
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return
	}
	switch name {
	case glueSeconds:
		d.GlueDPUSeconds = float64(n)
	case glueUSD:
		d.GlueUSD = float64(n) / nanoPerUSD
	case athenaBytes:
		d.AthenaBytes = n
	case athenaUSD:
		d.AthenaUSD = float64(n) / nanoPerUSD
	case embedTokens:
		d.EmbedTokens = n
	case embedUSD:
		d.EmbedUSD = float64(n) / nanoPerUSD
	default:
		d.readPart(name, n)
	}
}

func (d *CostDay) readPart(name string, n int64) {
	if w, ok := strings.CutPrefix(name, writersPart); ok {
		d.Writers[w] = n
		return
	}
	i := strings.LastIndex(name, ".")
	if i < 0 {
		return
	}
	field := name[i+1:]
	if m, ok := strings.CutPrefix(name[:i], bedrockPart); ok {
		d.Models[m] = addModelField(d.Models[m], field, n)
	}
	if s, ok := strings.CutPrefix(name[:i], storagePart); ok {
		line := d.Storage[s]
		switch field {
		case storageBytes:
			line.Bytes = n
		case modelUSD:
			line.USD = float64(n) / nanoPerUSD
		}
		d.Storage[s] = line
	}
}

func addModelField(m ModelSpend, field string, n int64) ModelSpend {
	switch field {
	case tokensIn:
		m.In = n
	case tokensOut:
		m.Out = n
	case modelTries:
		m.Tries = n
	case modelFailed:
		m.Failed = n
	case modelUSD:
		m.USD = float64(n) / nanoPerUSD
	}
	return m
}

// MonthCheck is the monthly Cost Explorer check: the ledger's stage total, Cost Explorer's bill for the stage tag,
// and the state in words when the check cannot run.
type MonthCheck struct {
	Month      string  `dynamodbav:"month"`
	LedgerUSD  float64 `dynamodbav:"ledgerUsd"`
	BillUSD    float64 `dynamodbav:"billUsd"`
	Ratio      float64 `dynamodbav:"ratio"`
	State      string  `dynamodbav:"state"`
	Words      string  `dynamodbav:"words"`
	CheckedAt  string  `dynamodbav:"checkedAt"`
	TagKey     string  `dynamodbav:"tagKey"`
	TagValue   string  `dynamodbav:"tagValue"`
	DaysInBook int     `dynamodbav:"daysInBook"`
}

// PutMonth stores the monthly check at COST#_stage / MONTH#<yyyy-mm>, replacing an earlier check of the month.
func (l *CostLedger) PutMonth(ctx context.Context, c MonthCheck) error {
	item := ledgerKey(CostStage, costMonthPrefix+c.Month)
	for k, v := range map[string]types.AttributeValue{
		"month": &types.AttributeValueMemberS{Value: c.Month}, "ledgerUsd": floatNumber(c.LedgerUSD), "billUsd": floatNumber(c.BillUSD),
		"ratio": floatNumber(c.Ratio), "state": &types.AttributeValueMemberS{Value: c.State}, "words": &types.AttributeValueMemberS{Value: c.Words},
		"checkedAt": &types.AttributeValueMemberS{Value: c.CheckedAt}, "tagKey": &types.AttributeValueMemberS{Value: c.TagKey},
		"tagValue": &types.AttributeValueMemberS{Value: c.TagValue}, "daysInBook": &types.AttributeValueMemberN{Value: strconv.Itoa(c.DaysInBook)},
	} {
		item[k] = v
	}
	if _, err := l.client.PutItem(ctx, &dynamodb.PutItemInput{TableName: aws.String(l.table), Item: item}); err != nil {
		return fmt.Errorf("store the cost check of %s: %w", c.Month, err)
	}
	return nil
}

// ReadMonth reads the monthly check of a month; false when none is stored.
func (l *CostLedger) ReadMonth(ctx context.Context, month string) (MonthCheck, bool, error) {
	out, err := l.client.GetItem(ctx, &dynamodb.GetItemInput{TableName: aws.String(l.table), Key: ledgerKey(CostStage, costMonthPrefix+month)})
	if err != nil {
		return MonthCheck{}, false, fmt.Errorf("read the cost check of %s: %w", month, err)
	}
	if len(out.Item) == 0 {
		return MonthCheck{}, false, nil
	}
	str := func(k string) string {
		if v, ok := out.Item[k].(*types.AttributeValueMemberS); ok {
			return v.Value
		}
		return ""
	}
	num := func(k string) float64 {
		v, _ := out.Item[k].(*types.AttributeValueMemberN)
		if v == nil {
			return 0
		}
		f, _ := strconv.ParseFloat(v.Value, 64)
		return f
	}
	return MonthCheck{Month: str("month"), LedgerUSD: num("ledgerUsd"), BillUSD: num("billUsd"), Ratio: num("ratio"), State: str("state"),
		Words: str("words"), CheckedAt: str("checkedAt"), TagKey: str("tagKey"), TagValue: str("tagValue"), DaysInBook: int(num("daysInBook"))}, true, nil
}

func floatNumber(f float64) *types.AttributeValueMemberN {
	return &types.AttributeValueMemberN{Value: strconv.FormatFloat(f, 'f', -1, 64)}
}
