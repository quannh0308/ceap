package store

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/quannh0308/ceap/services/internal/models/remedy"
)

// Remedy keeps the GAPS#, REMEDY#, REMEDYMODE#, REMEDYSTATE# and REMEDYCOST# records and moves the champion pointer.
type Remedy struct {
	client HealthAPI
	table  string
	now    func() time.Time
}

func NewRemedy(client HealthAPI, table string) *Remedy {
	return &Remedy{client: client, table: table, now: time.Now}
}

func rkey(pk, sk string) map[string]types.AttributeValue {
	return map[string]types.AttributeValue{"pk": hs(pk), "sk": hs(sk)}
}

func (r *Remedy) get(ctx context.Context, pk, sk string) (map[string]types.AttributeValue, error) {
	out, err := r.client.GetItem(ctx, &dynamodb.GetItemInput{TableName: aws.String(r.table), Key: rkey(pk, sk)})
	if err != nil {
		return nil, fmt.Errorf("read %s %s: %w", pk, sk, err)
	}
	return out.Item, nil
}

func (r *Remedy) getBody(ctx context.Context, pk, sk string, v any) (bool, error) {
	item, err := r.get(ctx, pk, sk)
	if err != nil {
		return false, err
	}
	body, ok := item["body"].(*types.AttributeValueMemberS)
	if !ok {
		return false, nil
	}
	return true, json.Unmarshal([]byte(body.Value), v)
}

func (r *Remedy) putBody(ctx context.Context, pk, sk string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("encode %s: %w", pk, err)
	}
	_, err = r.client.UpdateItem(ctx, &dynamodb.UpdateItemInput{TableName: aws.String(r.table), Key: rkey(pk, sk),
		UpdateExpression: aws.String("SET body = :b"), ExpressionAttributeValues: map[string]types.AttributeValue{":b": hs(string(raw))}})
	return err
}

func (r *Remedy) query(ctx context.Context, pk, prefix string, newestFirst bool, limit int32) ([]map[string]types.AttributeValue, error) {
	in := &dynamodb.QueryInput{TableName: aws.String(r.table), KeyConditionExpression: aws.String("pk = :pk AND begins_with(sk, :t)"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":pk": hs(pk), ":t": hs(prefix)}, ScanIndexForward: aws.Bool(!newestFirst)}
	if limit > 0 {
		in.Limit = aws.Int32(limit)
	}
	out, err := r.client.Query(ctx, in)
	if err != nil {
		return nil, fmt.Errorf("query %s: %w", pk, err)
	}
	return out.Items, nil
}

func (r *Remedy) ReadGaps(ctx context.Context, ref string) (*remedy.Gaps, error) {
	items, err := r.query(ctx, "GAPS#"+ref, "T#", true, 1)
	if err != nil || len(items) == 0 {
		return nil, err
	}
	body, ok := items[0]["body"].(*types.AttributeValueMemberS)
	if !ok {
		return nil, nil
	}
	var g remedy.Gaps
	if err := json.Unmarshal([]byte(body.Value), &g); err != nil {
		return nil, fmt.Errorf("decode the gaps of %s: %w", ref, err)
	}
	return &g, nil
}

func (r *Remedy) ReadMode(ctx context.Context, ref string) (string, error) {
	item, err := r.get(ctx, "REMEDYMODE#"+ref, "MODE")
	if v, ok := item["mode"].(*types.AttributeValueMemberS); ok && err == nil {
		return v.Value, nil
	}
	return remedy.Propose, err
}

func (r *Remedy) PutMode(ctx context.Context, ref, mode string) error {
	_, err := r.client.UpdateItem(ctx, &dynamodb.UpdateItemInput{TableName: aws.String(r.table), Key: rkey("REMEDYMODE#"+ref, "MODE"),
		UpdateExpression: aws.String("SET #m = :m"), ExpressionAttributeNames: map[string]string{"#m": "mode"},
		ExpressionAttributeValues: map[string]types.AttributeValue{":m": hs(mode)}})
	return err
}

func (r *Remedy) ListEvents(ctx context.Context, ref string) ([]remedy.Event, error) {
	items, err := r.query(ctx, "REMEDY#"+ref, "E#", false, 0)
	if err != nil {
		return nil, err
	}
	out := []remedy.Event{}
	for _, item := range items {
		body, ok := item["body"].(*types.AttributeValueMemberS)
		if !ok {
			continue
		}
		var e remedy.Event
		if json.Unmarshal([]byte(body.Value), &e) == nil {
			out = append(out, e)
		}
	}
	return out, nil
}

func (r *Remedy) AddEvent(ctx context.Context, ref string, e remedy.Event) error {
	at := r.now().UTC()
	if e.At == "" {
		e.At = at.Format(time.RFC3339)
	}
	return r.putBody(ctx, "REMEDY#"+ref, "E#"+at.Format("2006-01-02T15:04:05.000000Z"), e)
}

func (r *Remedy) ReadProposal(ctx context.Context, ref string, rung int) (*remedy.Proposal, error) {
	var p remedy.Proposal
	found, err := r.getBody(ctx, "REMEDY#"+ref, "PROPOSAL#"+strconv.Itoa(rung), &p)
	if err != nil || !found {
		return nil, err
	}
	return &p, nil
}

func (r *Remedy) PutProposal(ctx context.Context, ref string, rung int, p remedy.Proposal) error {
	return r.putBody(ctx, "REMEDY#"+ref, "PROPOSAL#"+strconv.Itoa(rung), p)
}

func versionOf(item map[string]types.AttributeValue) int {
	if v, ok := item["version"].(*types.AttributeValueMemberN); ok {
		n, _ := strconv.Atoi(v.Value)
		return n
	}
	return 0
}

func (r *Remedy) ReadPointer(ctx context.Context, ref string) (champion, previous int, err error) {
	pointer, err := r.get(ctx, "MODEL#"+ref, "CHAMPION")
	if err != nil {
		return 0, 0, err
	}
	prev, err := r.get(ctx, "MODEL#"+ref, "PREV#")
	return versionOf(pointer), versionOf(prev), err
}

// MovePointer moves the champion to a version and keeps the version it left in PREV#.
func (r *Remedy) MovePointer(ctx context.Context, ref string, to, from int, reason string) error {
	_, err := r.client.UpdateItem(ctx, &dynamodb.UpdateItemInput{TableName: aws.String(r.table), Key: rkey("MODEL#"+ref, "CHAMPION"),
		UpdateExpression: aws.String("SET version = :v"), ConditionExpression: aws.String("version = :old"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":v": hn(strconv.Itoa(to)), ":old": hn(strconv.Itoa(from))}})
	if err != nil {
		return fmt.Errorf("move the champion of %s: %w", ref, err)
	}
	_, err = r.client.UpdateItem(ctx, &dynamodb.UpdateItemInput{TableName: aws.String(r.table), Key: rkey("MODEL#"+ref, "PREV#"),
		UpdateExpression:          aws.String("SET version = :v, movedAt = :t, reason = :r"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":v": hn(strconv.Itoa(from)), ":t": hs(r.now().UTC().Format(time.RFC3339)), ":r": hs(reason)}})
	return err
}

func (r *Remedy) ReadOverride(ctx context.Context, ref string) (*remedy.Override, error) {
	var o remedy.Override
	found, err := r.getBody(ctx, "REMEDYSTATE#"+ref, "STATE", &o)
	if err != nil || !found {
		return nil, err
	}
	return &o, nil
}

func (r *Remedy) PutOverride(ctx context.Context, ref string, o remedy.Override) error {
	return r.putBody(ctx, "REMEDYSTATE#"+ref, "STATE", o)
}

func (r *Remedy) MonthSpent(ctx context.Context, ref, month string) ([6]float64, error) {
	var out [6]float64
	item, err := r.get(ctx, "REMEDYCOST#"+ref, "M#"+month)
	for i := range out {
		if v, ok := item["r"+strconv.Itoa(i)].(*types.AttributeValueMemberN); ok {
			out[i], _ = strconv.ParseFloat(v.Value, 64)
		}
	}
	return out, err
}

func (r *Remedy) AddSpent(ctx context.Context, ref, month string, rung int, usd float64) error {
	_, err := r.client.UpdateItem(ctx, &dynamodb.UpdateItemInput{TableName: aws.String(r.table), Key: rkey("REMEDYCOST#"+ref, "M#"+month),
		UpdateExpression: aws.String("ADD #r :c"), ExpressionAttributeNames: map[string]string{"#r": "r" + strconv.Itoa(rung)},
		ExpressionAttributeValues: map[string]types.AttributeValue{":c": hn(strconv.FormatFloat(usd, 'f', 4, 64))}})
	return err
}
