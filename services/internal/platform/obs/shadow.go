package obs

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatch"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatch/types"
)

type MetricDataAPI interface {
	GetMetricData(ctx context.Context, in *cloudwatch.GetMetricDataInput, opts ...func(*cloudwatch.Options)) (*cloudwatch.GetMetricDataOutput, error)
}

// operationLabel makes CloudWatch name each series by its operation; a search result is otherwise named by its metric.
const operationLabel = "${PROP('Dim.operation')}"

// ShadowCount is how many calls of one operation mode on would have refused.
type ShadowCount struct {
	Operation string
	Count     int
}

// ShadowRefusals reads the stage's access_denied_shadow count per operation, from the log metric filter.
type ShadowRefusals struct {
	Client MetricDataAPI
	Stage  string
}

// CountShadowRefusals sums the refusals of each operation over the window ending now, the largest first.
func (s ShadowRefusals) CountShadowRefusals(ctx context.Context, now time.Time, window time.Duration) ([]ShadowCount, error) {
	period := int32(window / time.Second)
	expr := fmt.Sprintf(`SEARCH('{ceap-%s/access,operation} MetricName="ShadowRefusals"', 'Sum', %d)`, s.Stage, period)
	in := &cloudwatch.GetMetricDataInput{
		StartTime: aws.Time(now.Add(-window)), EndTime: aws.Time(now),
		MetricDataQueries: []types.MetricDataQuery{{Id: aws.String("shadow"), Expression: aws.String(expr), Period: aws.Int32(period), Label: aws.String(operationLabel)}},
	}
	sums := map[string]float64{}
	for {
		out, err := s.Client.GetMetricData(ctx, in)
		if err != nil {
			return nil, fmt.Errorf("read shadow refusals: %w", err)
		}
		for _, r := range out.MetricDataResults {
			for _, v := range r.Values {
				sums[aws.ToString(r.Label)] += v
			}
		}
		if in.NextToken = out.NextToken; in.NextToken == nil {
			break
		}
	}
	counts := make([]ShadowCount, 0, len(sums))
	for op, v := range sums {
		counts = append(counts, ShadowCount{Operation: op, Count: int(v)})
	}
	sort.Slice(counts, func(i, j int) bool {
		return counts[i].Count > counts[j].Count || counts[i].Count == counts[j].Count && counts[i].Operation < counts[j].Operation
	})
	return counts, nil
}
