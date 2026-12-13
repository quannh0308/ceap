package candidate

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

const (
	DriftLimit  = 0.2
	driftPrefix = "WEEK#"
)

type FeatureDrift struct {
	Feature string
	PSI     float64
	Drifted bool
}

type Drift struct {
	Week     string
	Limit    float64
	Features []FeatureDrift
}

type driftItem struct {
	SK  string             `dynamodbav:"sk"`
	PSI map[string]float64 `dynamodbav:"psi"`
}

func DriftKey(program string) string { return "DRIFT#" + program }

func (r *Registry) ReadDrift(ctx context.Context, program string) (*Drift, error) {
	out, err := r.db.Query(ctx, &dynamodb.QueryInput{
		TableName: aws.String(r.table), KeyConditionExpression: aws.String("pk = :pk"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":pk": &types.AttributeValueMemberS{Value: DriftKey(program)}},
		ScanIndexForward:          aws.Bool(false), Limit: aws.Int32(1),
	})
	if err != nil {
		return nil, fmt.Errorf("read drift of %s: %w", program, err)
	}
	var items []driftItem
	if err := attributevalue.UnmarshalListOfMaps(out.Items, &items); err != nil {
		return nil, fmt.Errorf("read drift of %s: %w", program, err)
	}
	if len(items) == 0 {
		return nil, nil
	}
	newest := slices.MaxFunc(items, func(a, b driftItem) int { return strings.Compare(a.SK, b.SK) })
	return buildDrift(newest), nil
}

func buildDrift(it driftItem) *Drift {
	d := &Drift{Week: strings.TrimPrefix(it.SK, driftPrefix), Limit: DriftLimit, Features: []FeatureDrift{}}
	for _, f := range slices.Sorted(maps.Keys(it.PSI)) {
		d.Features = append(d.Features, FeatureDrift{Feature: f, PSI: it.PSI[f], Drifted: it.PSI[f] > DriftLimit})
	}
	slices.SortStableFunc(d.Features, func(a, b FeatureDrift) int { return cmp.Compare(b.PSI, a.PSI) })
	return d
}
