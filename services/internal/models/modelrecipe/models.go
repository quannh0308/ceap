package modelrecipe

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

const datasetPrefix = "DATASET#"

func ModelPath(recipeID string, version int) string {
	return fmt.Sprintf("models/%s/%d/", recipeID, version)
}

func (s *Store) Models(ctx context.Context, recipeID string) ([]Model, error) {
	items, err := s.query(ctx, RecipePrefix+recipeID, ModelPrefix, true, 0)
	if err != nil {
		return nil, err
	}
	var out []Model
	err = attributevalue.UnmarshalListOfMaps(items, &out)
	return out, err
}

func (s *Store) NextModel(ctx context.Context, recipeID string) (int, error) {
	models, err := s.Models(ctx, recipeID)
	if err != nil {
		return 0, err
	}
	next := 1
	for i := range models {
		next = max(next, models[i].Version+1)
	}
	return next, nil
}

type DataVersion struct {
	Version  int
	RowCount int64
	Table    string
}

// Currents answers each table's current data version from the store, as the data block reads it.
func (s *Store) Currents(ctx context.Context) CurrentVersion {
	return func(table string) (int, error) {
		d, err := s.LatestData(ctx, table)
		return d.Version, err
	}
}

func (s *Store) LatestData(ctx context.Context, dataset string) (DataVersion, error) {
	out, err := s.db.Query(ctx, &dynamodb.QueryInput{TableName: aws.String(s.table), KeyConditionExpression: aws.String("pk = :p AND begins_with(sk, :s)"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":p": &types.AttributeValueMemberS{Value: datasetPrefix + dataset}, ":s": &types.AttributeValueMemberS{Value: VersionPrefix}},
		ScanIndexForward:          aws.Bool(false), Limit: aws.Int32(1), ConsistentRead: aws.Bool(true)})
	if err != nil {
		return DataVersion{}, fmt.Errorf("query the data versions of %s: %w", dataset, err)
	}
	if len(out.Items) == 0 {
		return DataVersion{}, fmt.Errorf("data %s: %w", dataset, ErrNotFound)
	}
	var item struct {
		SK       string `dynamodbav:"sk"`
		RowCount int64  `dynamodbav:"rowCount"`
		Table    string `dynamodbav:"table"`
	}
	if err := attributevalue.UnmarshalMap(out.Items[0], &item); err != nil {
		return DataVersion{}, fmt.Errorf("decode the data version of %s: %w", dataset, err)
	}
	n, _ := strconv.Atoi(strings.TrimPrefix(item.SK, VersionPrefix))
	return DataVersion{Version: n, RowCount: item.RowCount, Table: item.Table}, nil
}

// Recalibrate writes a new model version that keeps the champion's files and moves to it as an
// auto-promotion, so a calibration change is one pointer move that can be rolled back.
func (s *Store) Recalibrate(ctx context.Context, recipeID, by, reason string) (MoveRecord, error) {
	live, err := s.GetLive(ctx, recipeID)
	if err != nil {
		return MoveRecord{}, err
	}
	if live.Champion.Version == 0 {
		return MoveRecord{}, fmt.Errorf("%w: %s has no champion to recalibrate", ErrBadMove, recipeID)
	}
	champ, err := s.GetModel(ctx, recipeID, live.Champion.Version)
	if err != nil {
		return MoveRecord{}, err
	}
	next, err := s.NextModel(ctx, recipeID)
	if err != nil {
		return MoveRecord{}, err
	}
	m := champ
	m.Version, m.RecipeVersion, m.Passed, m.TrainedAt = next, live.RecipeVersion, true, s.Now().UTC()
	if err := s.PutModel(ctx, recipeID, m); err != nil {
		return MoveRecord{}, err
	}
	return s.Move(ctx, MoveRequest{RecipeID: recipeID, Kind: MoveAutoPromote, To: Pointer{RecipeVersion: live.RecipeVersion, ModelVersion: next}, By: by, Reason: reason})
}
