package store

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

type OnlineAPI interface {
	GetItem(ctx context.Context, in *dynamodb.GetItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error)
	PutItem(ctx context.Context, in *dynamodb.PutItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error)
}

type OnlineScore struct {
	Program      string
	Subject      string
	Score        float64
	ModelVersion int
	Shadow       bool
	ColdSubject  bool
	At           time.Time
}

type Online struct {
	client OnlineAPI
	table  string
}

func NewOnline(client OnlineAPI, table string) *Online {
	return &Online{client: client, table: table}
}

func FeatureKey(programID string) string { return "FEATURES#" + programID }

func OnlineScoreKey(programID string, day time.Time) string {
	return "ONLINE#" + programID + "#" + day.UTC().Format(time.DateOnly)
}

func (s *Online) GetFeatureRow(ctx context.Context, programID, subject string) (map[string]float64, error) {
	out, err := s.client.GetItem(ctx, &dynamodb.GetItemInput{TableName: aws.String(s.table), Key: map[string]types.AttributeValue{
		"pk": &types.AttributeValueMemberS{Value: FeatureKey(programID)},
		"sk": &types.AttributeValueMemberS{Value: "SUBJECT#" + subject},
	}})
	if err != nil {
		return nil, fmt.Errorf("get feature row %s/%s: %w", programID, subject, err)
	}
	m, ok := out.Item["features"].(*types.AttributeValueMemberM)
	if !ok {
		return nil, nil
	}
	return readNumbers(m.Value), nil
}

func readNumbers(in map[string]types.AttributeValue) map[string]float64 {
	row := make(map[string]float64, len(in))
	for k, v := range in {
		n, ok := v.(*types.AttributeValueMemberN)
		if !ok {
			continue
		}
		if f, err := strconv.ParseFloat(n.Value, 64); err == nil {
			row[k] = f
		}
	}
	return row
}

func (s *Online) PutOnlineScore(ctx context.Context, o OnlineScore) error {
	_, err := s.client.PutItem(ctx, &dynamodb.PutItemInput{TableName: aws.String(s.table), Item: map[string]types.AttributeValue{
		"pk":           &types.AttributeValueMemberS{Value: OnlineScoreKey(o.Program, o.At)},
		"sk":           &types.AttributeValueMemberS{Value: "SUBJECT#" + o.Subject},
		"subject":      &types.AttributeValueMemberS{Value: o.Subject},
		"score":        &types.AttributeValueMemberN{Value: strconv.FormatFloat(o.Score, 'g', -1, 64)},
		"modelVersion": &types.AttributeValueMemberN{Value: strconv.Itoa(o.ModelVersion)},
		"shadow":       &types.AttributeValueMemberBOOL{Value: o.Shadow},
		"coldSubject":  &types.AttributeValueMemberBOOL{Value: o.ColdSubject},
		"at":           &types.AttributeValueMemberS{Value: o.At.UTC().Format(time.RFC3339)},
	}})
	if err != nil {
		return fmt.Errorf("put online score %s/%s: %w", o.Program, o.Subject, err)
	}
	return nil
}

func (s *Online) GetShadowState(ctx context.Context, programID string) (bool, error) {
	out, err := s.client.GetItem(ctx, &dynamodb.GetItemInput{TableName: aws.String(s.table), Key: map[string]types.AttributeValue{
		"pk": &types.AttributeValueMemberS{Value: ProgramKey(programID)},
		"sk": &types.AttributeValueMemberS{Value: "ONLINE"},
	}})
	if err != nil {
		return true, fmt.Errorf("get online state of %s: %w", programID, err)
	}
	live, ok := out.Item["live"].(*types.AttributeValueMemberBOOL)
	return !ok || !live.Value, nil
}
