package obs

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatch"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatch/types"
)

type AlarmAPI interface {
	DescribeAlarms(ctx context.Context, in *cloudwatch.DescribeAlarmsInput, opts ...func(*cloudwatch.Options)) (*cloudwatch.DescribeAlarmsOutput, error)
}

type FiringAlarm struct {
	Name, Description string
	Since             time.Time
}

// Alarms lists the stage's CloudWatch alarms that are in ALARM.
type Alarms struct {
	Client AlarmAPI
	Prefix string
}

func (a Alarms) ListFiringAlarms(ctx context.Context) ([]FiringAlarm, error) {
	in := &cloudwatch.DescribeAlarmsInput{
		AlarmNamePrefix: aws.String(a.Prefix), StateValue: types.StateValueAlarm,
		AlarmTypes: []types.AlarmType{types.AlarmTypeMetricAlarm, types.AlarmTypeCompositeAlarm},
	}
	var out []FiringAlarm
	for {
		page, err := a.Client.DescribeAlarms(ctx, in)
		if err != nil {
			return nil, fmt.Errorf("list alarms %s*: %w", a.Prefix, err)
		}
		for i := range page.MetricAlarms {
			m := &page.MetricAlarms[i]
			out = append(out, FiringAlarm{Name: aws.ToString(m.AlarmName), Description: aws.ToString(m.AlarmDescription), Since: aws.ToTime(m.StateUpdatedTimestamp)})
		}
		for i := range page.CompositeAlarms {
			c := &page.CompositeAlarms[i]
			out = append(out, FiringAlarm{Name: aws.ToString(c.AlarmName), Description: aws.ToString(c.AlarmDescription), Since: aws.ToTime(c.StateUpdatedTimestamp)})
		}
		if page.NextToken == nil {
			slices.SortFunc(out, func(x, y FiringAlarm) int { return y.Since.Compare(x.Since) })
			return out, nil
		}
		in.NextToken = page.NextToken
	}
}
