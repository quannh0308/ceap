package store

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/quannh0308/ceap/services/internal/understand/timeline"
)

const timelinePrefix = "TIMELINE#"

// Timeline keeps one item per step of a dataset version: TIMELINE#<dataset> / VERSION#<n>#<step>. Each write is one
// update, so steps that run at once never overwrite each other.
type Timeline struct {
	client DynamoAPI
	table  string
}

func NewTimeline(client DynamoAPI, table string) *Timeline {
	return &Timeline{client: client, table: table}
}

type timelineItem struct {
	SK          string `dynamodbav:"sk"`
	Step        string `dynamodbav:"step"`
	Trigger     string `dynamodbav:"trigger"`
	StartedAt   string `dynamodbav:"startedAt"`
	LastStarted string `dynamodbav:"lastStartedAt"`
	EndedAt     string `dynamodbav:"endedAt"`
	Outcome     string `dynamodbav:"outcome"`
	FirstBegun  string `dynamodbav:"firstBegunAt"`
	FirstEnded  string `dynamodbav:"firstEndedAt"`
	Runs        int    `dynamodbav:"runs"`
	Understood  string `dynamodbav:"understoodAt"`
}

func timelineSK(version int, step string) string {
	return fmt.Sprintf("VERSION#%06d#%s", version, step)
}

// stamp keeps the milliseconds, so two steps a second apart still sort.
func stamp(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }

func (s *Timeline) Begin(ctx context.Context, id string, version int, step, trigger string, at time.Time) error {
	return s.update(ctx, id, version, step,
		"SET #st = :step, #sa = if_not_exists(#sa, :at), #fb = if_not_exists(#fb, :at), #tr = if_not_exists(#tr, :tr), #ls = :at ADD #rn :one",
		map[string]types.AttributeValue{":step": stringValue(step), ":at": stringValue(stamp(at)), ":tr": stringValue(trigger), ":one": &types.AttributeValueMemberN{Value: "1"}})
}

func (s *Timeline) Finish(ctx context.Context, id string, version int, step, outcome string, at time.Time) error {
	return s.update(ctx, id, version, step, "SET #st = :step, #ea = :at, #fe = if_not_exists(#fe, :at), #oc = :o",
		map[string]types.AttributeValue{":step": stringValue(step), ":at": stringValue(stamp(at)), ":o": stringValue(outcome)})
}

// Close keeps, once, when the version was first understood; a later call keeps the first time.
func (s *Timeline) Close(ctx context.Context, id string, version int, at time.Time) error {
	return s.update(ctx, id, version, timeline.StepBrief, "SET #ua = if_not_exists(#ua, :at)", map[string]types.AttributeValue{":at": stringValue(stamp(at))})
}

func (s *Timeline) update(ctx context.Context, id string, version int, step, expr string, values map[string]types.AttributeValue) error {
	_, err := s.client.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName: aws.String(s.table), Key: itemKey(timelinePrefix+id, timelineSK(version, step)), UpdateExpression: aws.String(expr),
		ExpressionAttributeNames: namesIn(expr), ExpressionAttributeValues: values,
	})
	if err != nil {
		return fmt.Errorf("record the %s step of %s version %d: %w", step, id, version, err)
	}
	return nil
}

var timelineNames = map[string]string{"#st": "step", "#sa": "startedAt", "#tr": "trigger", "#ls": "lastStartedAt", "#ea": "endedAt", "#oc": "outcome", "#fb": "firstBegunAt", "#fe": "firstEndedAt",
	"#rn": "runs", "#ua": "understoodAt"}

// namesIn are the attribute names an update uses; DynamoDB refuses a name the expression does not use.
func namesIn(expr string) map[string]string {
	out := map[string]string{}
	for k, v := range timelineNames {
		if strings.Contains(expr, k) {
			out[k] = v
		}
	}
	return out
}

func (s *Timeline) ReadMarks(ctx context.Context, id string, version int) ([]timeline.Mark, error) {
	prefix := fmt.Sprintf("VERSION#%06d#", version)
	var items []timelineItem
	var start map[string]types.AttributeValue
	for {
		out, err := s.client.Query(ctx, &dynamodb.QueryInput{
			TableName: aws.String(s.table), KeyConditionExpression: aws.String("pk = :pk AND begins_with(sk, :sk)"),
			ExpressionAttributeValues: map[string]types.AttributeValue{":pk": stringValue(timelinePrefix + id), ":sk": stringValue(prefix)},
			ExclusiveStartKey:         start,
		})
		if err != nil {
			return nil, fmt.Errorf("read the timeline of %s version %d: %w", id, version, err)
		}
		var page []timelineItem
		if err := attributevalue.UnmarshalListOfMaps(out.Items, &page); err != nil {
			return nil, fmt.Errorf("decode the timeline of %s: %w", id, err)
		}
		items = append(items, page...)
		if start = out.LastEvaluatedKey; len(start) == 0 {
			break
		}
	}
	return convertMarks(items, prefix), nil
}

func convertMarks(items []timelineItem, prefix string) []timeline.Mark {
	out := make([]timeline.Mark, 0, len(items))
	for i := range items {
		it := &items[i]
		if !strings.HasPrefix(it.SK, prefix) {
			continue
		}
		out = append(out, timeline.Mark{Step: it.Step, Trigger: it.Trigger, StartedAt: parseStamp(it.StartedAt),
			LastStarted: parseStamp(it.LastStarted), EndedAt: parseStamp(it.EndedAt), Outcome: it.Outcome, FirstBegun: parseStamp(it.FirstBegun),
			FirstEnded: parseStamp(it.FirstEnded), Runs: it.Runs, UnderstoodAt: parseStamp(it.Understood)})
	}
	return out
}
