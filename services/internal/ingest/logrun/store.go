// Package logrun keeps what each log run read (a LastModified watermark and a ledger of keys with their ETags),
// unpacks archives into gz parts for the log job, sizes the job in lines and commits a run once it is READY.
package logrun

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/quannh0308/ceap/services/internal/ingest/source"
)

const (
	batchSize       = 25
	maxBatchRetries = 8
	DefaultOverlap  = time.Hour
	ledgerSlack     = 24 * time.Hour
)

var (
	ErrUnprocessed = errors.New("the ledger write left items unprocessed after all retries")
	ErrMoved       = errors.New("the watermark moved under this run")
)

// DynamoAPI is the part of DynamoDB the ledger calls.
type DynamoAPI interface {
	GetItem(ctx context.Context, in *dynamodb.GetItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error)
	Query(ctx context.Context, in *dynamodb.QueryInput, opts ...func(*dynamodb.Options)) (*dynamodb.QueryOutput, error)
	UpdateItem(ctx context.Context, in *dynamodb.UpdateItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.UpdateItemOutput, error)
	BatchWriteItem(ctx context.Context, in *dynamodb.BatchWriteItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.BatchWriteItemOutput, error)
}

// Store keeps the bookmark, the ledger and the template texts of every log dataset in the state table.
type Store struct {
	Client DynamoAPI
	Table  string
	Sleep  func(time.Duration)
}

// Bookmark is the LastModified watermark of the last committed run and the run counter.
type Bookmark struct {
	LastModified time.Time
	Run          int
}

func bookmarkKey(dataset string) map[string]types.AttributeValue {
	return map[string]types.AttributeValue{"pk": s("LOGBM#" + dataset), "sk": s("WATERMARK")}
}

func s(v string) types.AttributeValue { return &types.AttributeValueMemberS{Value: v} }

func n(v int64) types.AttributeValue {
	return &types.AttributeValueMemberN{Value: strconv.FormatInt(v, 10)}
}

func readS(item map[string]types.AttributeValue, name string) string {
	if v, ok := item[name].(*types.AttributeValueMemberS); ok {
		return v.Value
	}
	return ""
}

func readN(item map[string]types.AttributeValue, name string) int64 {
	if v, ok := item[name].(*types.AttributeValueMemberN); ok {
		got, _ := strconv.ParseInt(v.Value, 10, 64)
		return got
	}
	return 0
}

func (st Store) ReadBookmark(ctx context.Context, dataset string) (Bookmark, error) {
	out, err := st.Client.GetItem(ctx, &dynamodb.GetItemInput{TableName: aws.String(st.Table), Key: bookmarkKey(dataset), ConsistentRead: aws.Bool(true)})
	if err != nil {
		return Bookmark{}, fmt.Errorf("read the bookmark of %s: %w", dataset, err)
	}
	var bm Bookmark
	if raw := readS(out.Item, "lastModified"); raw != "" {
		if bm.LastModified, err = time.Parse(time.RFC3339Nano, raw); err != nil {
			return Bookmark{}, fmt.Errorf("read the bookmark of %s: %w", dataset, err)
		}
	}
	bm.Run = int(readN(out.Item, "run"))
	return bm, nil
}

// TakeRun counts up the dataset's run number, so two runs never share one.
func (st Store) TakeRun(ctx context.Context, dataset string) (int, error) {
	out, err := st.Client.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName: aws.String(st.Table), Key: bookmarkKey(dataset), UpdateExpression: aws.String("ADD nextRun :one"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":one": n(1)}, ReturnValues: types.ReturnValueUpdatedNew,
	})
	if err != nil {
		return 0, fmt.Errorf("take a run number for %s: %w", dataset, err)
	}
	return int(readN(out.Attributes, "nextRun")), nil
}

// ReadLedger returns the keys with their ETags read inside the overlap window, and the keys whose entries expired.
func (st Store) ReadLedger(ctx context.Context, dataset string, now time.Time, overlap time.Duration) (seen map[string]string, expired []string, err error) {
	seen = map[string]string{}
	cut := now.Add(-overlap - ledgerSlack).Unix()
	in := &dynamodb.QueryInput{TableName: aws.String(st.Table), KeyConditionExpression: aws.String("pk = :pk"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":pk": s("LOGFILE#" + dataset)}}
	for {
		out, err := st.Client.Query(ctx, in)
		if err != nil {
			return nil, nil, fmt.Errorf("read the ledger of %s: %w", dataset, err)
		}
		for _, item := range out.Items {
			key := readS(item, "key")
			if readN(item, "expiresAt") < cut {
				expired = append(expired, key)
				continue
			}
			seen[key] = readS(item, "etag")
		}
		if len(out.LastEvaluatedKey) == 0 {
			return seen, expired, nil
		}
		in.ExclusiveStartKey = out.LastEvaluatedKey
	}
}

func fileKey(dataset, key string) map[string]types.AttributeValue {
	return map[string]types.AttributeValue{"pk": s("LOGFILE#" + dataset), "sk": s("K#" + key)}
}

// PutFiles writes one ledger item per file, 25 a call, and retries the unprocessed items; one transaction would
// hold at most 100 files.
func (st Store) PutFiles(ctx context.Context, dataset string, run int, files []source.LogFile, expires time.Time) error {
	reqs := make([]types.WriteRequest, 0, len(files))
	for _, f := range files {
		item := fileKey(dataset, f.Key)
		item["key"], item["etag"], item["run"], item["expiresAt"] = s(f.Key), s(f.ETag), n(int64(run)), n(expires.Unix())
		if !f.LastModified.IsZero() {
			item["lastModified"] = s(f.LastModified.UTC().Format(time.RFC3339Nano))
		}
		reqs = append(reqs, types.WriteRequest{PutRequest: &types.PutRequest{Item: item}})
	}
	return st.writeBatches(ctx, reqs)
}

// DeleteFiles removes ledger entries older than the overlap window plus one day.
func (st Store) DeleteFiles(ctx context.Context, dataset string, keys []string) error {
	reqs := make([]types.WriteRequest, 0, len(keys))
	for _, k := range keys {
		reqs = append(reqs, types.WriteRequest{DeleteRequest: &types.DeleteRequest{Key: fileKey(dataset, k)}})
	}
	return st.writeBatches(ctx, reqs)
}

func (st Store) writeBatches(ctx context.Context, reqs []types.WriteRequest) error {
	for start := 0; start < len(reqs); start += batchSize {
		pending := reqs[start:min(start+batchSize, len(reqs))]
		for try := 0; len(pending) > 0; try++ {
			if try == maxBatchRetries {
				return fmt.Errorf("%w: %d items", ErrUnprocessed, len(pending))
			}
			if try > 0 && st.Sleep != nil {
				st.Sleep(time.Duration(1<<try) * 50 * time.Millisecond)
			}
			out, err := st.Client.BatchWriteItem(ctx, &dynamodb.BatchWriteItemInput{RequestItems: map[string][]types.WriteRequest{st.Table: pending}})
			if err != nil {
				return fmt.Errorf("write the ledger: %w", err)
			}
			pending = out.UnprocessedItems[st.Table]
		}
	}
	return nil
}

// MoveWatermark moves the watermark to next only when it still holds old, so two commits never both move it.
func (st Store) MoveWatermark(ctx context.Context, dataset string, old Bookmark, next time.Time, run int) error {
	values := map[string]types.AttributeValue{":next": s(next.UTC().Format(time.RFC3339Nano)), ":run": n(int64(run))}
	cond := "attribute_not_exists(lastModified)"
	if !old.LastModified.IsZero() {
		cond = "lastModified = :old"
		values[":old"] = s(old.LastModified.UTC().Format(time.RFC3339Nano))
	}
	_, err := st.Client.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName: aws.String(st.Table), Key: bookmarkKey(dataset), UpdateExpression: aws.String("SET lastModified = :next, #r = :run"),
		ConditionExpression: aws.String(cond), ExpressionAttributeNames: map[string]string{"#r": "run"}, ExpressionAttributeValues: values,
	})
	var failed *types.ConditionalCheckFailedException
	if errors.As(err, &failed) {
		return fmt.Errorf("%w: %s", ErrMoved, dataset)
	}
	if err != nil {
		return fmt.Errorf("move the watermark of %s: %w", dataset, err)
	}
	return nil
}

// Template is one template's text and its lines in one run.
type Template struct {
	Text  string `json:"text"`
	Count int64  `json:"count"`
}

// PutTemplates writes each template's text, its lines in the last run that saw it, and the runs it was first and last seen in.
func (st Store) PutTemplates(ctx context.Context, dataset string, run int, got map[string]Template) error {
	for id, t := range got {
		_, err := st.Client.UpdateItem(ctx, &dynamodb.UpdateItemInput{
			TableName: aws.String(st.Table), Key: map[string]types.AttributeValue{"pk": s("LOGTPL#" + dataset), "sk": s("T#" + id)},
			UpdateExpression:          aws.String("SET #t = :t, #c = :c, lastRun = :r, firstRun = if_not_exists(firstRun, :r)"),
			ExpressionAttributeNames:  map[string]string{"#t": "text", "#c": "count"},
			ExpressionAttributeValues: map[string]types.AttributeValue{":t": s(t.Text), ":r": n(int64(run)), ":c": n(t.Count)},
		})
		if err != nil {
			return fmt.Errorf("write template %s of %s: %w", id, dataset, err)
		}
	}
	return nil
}
