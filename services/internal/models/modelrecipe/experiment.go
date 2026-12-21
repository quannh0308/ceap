package modelrecipe

import (
	"context"
	"errors"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

const (
	ExperimentUSD    = 2.00
	ExperimentTrials = 8
	experimentPrefix = "EXPERIMENT#"
	costKey          = "COST"
	unitPrefix       = "UNIT#"
	unitMeta         = "META"
	ownerKey         = "OWNER"
)

type Caps struct {
	USD    float64
	Trials int
}

type ExperimentCost struct {
	CapUSD  float64 `dynamodbav:"capUsd"`
	CostUSD float64 `dynamodbav:"costUsd"`
}

// ExperimentCaps reads the two experiment caps of the team that owns a family; a team that set none gets 8 trials and 2.00 USD.
func (s *Store) ExperimentCaps(ctx context.Context, family string) (Caps, error) {
	caps := Caps{USD: ExperimentUSD, Trials: ExperimentTrials}
	var owner struct {
		Unit string `dynamodbav:"unit"`
	}
	if err := s.get(ctx, datasetPrefix+family, ownerKey, &owner); errors.Is(err, ErrNotFound) || owner.Unit == "" {
		return caps, nil
	} else if err != nil {
		return caps, err
	}
	var unit struct {
		USD    *float64 `dynamodbav:"experimentUsd"`
		Trials *int     `dynamodbav:"experimentTrials"`
	}
	if err := s.get(ctx, unitPrefix+owner.Unit, unitMeta, &unit); err != nil && !errors.Is(err, ErrNotFound) {
		return caps, err
	}
	if unit.USD != nil && *unit.USD > 0 {
		caps.USD = *unit.USD
	}
	if unit.Trials != nil && *unit.Trials > 0 {
		caps.Trials = min(*unit.Trials, ExperimentTrials)
	}
	return caps, nil
}

// OpenExperiment writes the experiment's COST item with its cap once and returns the running total.
func (s *Store) OpenExperiment(ctx context.Context, id string, capUSD float64) (ExperimentCost, error) {
	err := s.putNew(ctx, experimentPrefix+id, costKey, ExperimentCost{CapUSD: capUSD})
	if err != nil && !errors.Is(err, ErrExists) {
		return ExperimentCost{}, err
	}
	var c ExperimentCost
	err = s.get(ctx, experimentPrefix+id, costKey, &c)
	return c, err
}

// AddExperimentCost settles what a trial block spent into the experiment's running total.
func (s *Store) AddExperimentCost(ctx context.Context, id string, usd float64) (ExperimentCost, error) {
	var c ExperimentCost
	if err := s.get(ctx, experimentPrefix+id, costKey, &c); err != nil {
		return ExperimentCost{}, err
	}
	c.CostUSD += usd
	_, err := s.db.UpdateItem(ctx, &dynamodb.UpdateItemInput{TableName: aws.String(s.table), Key: key(experimentPrefix+id, costKey),
		UpdateExpression:          aws.String("SET costUsd = :u"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":u": &types.AttributeValueMemberN{Value: fmt.Sprint(c.CostUSD)}}})
	if err != nil {
		return ExperimentCost{}, fmt.Errorf("add to the cost of experiment %s: %w", id, err)
	}
	return c, nil
}
