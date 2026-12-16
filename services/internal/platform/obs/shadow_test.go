package obs

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatch"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatch/types"
)

type pagedMetrics struct {
	pages []*cloudwatch.GetMetricDataOutput
	in    []*cloudwatch.GetMetricDataInput
	err   error
}

func (p *pagedMetrics) GetMetricData(_ context.Context, in *cloudwatch.GetMetricDataInput, _ ...func(*cloudwatch.Options)) (*cloudwatch.GetMetricDataOutput, error) {
	copied := *in
	p.in = append(p.in, &copied)
	if p.err != nil {
		return nil, p.err
	}
	out := p.pages[0]
	p.pages = p.pages[1:]
	return out, nil
}

func result(op string, values ...float64) types.MetricDataResult {
	return types.MetricDataResult{Label: aws.String(op), Values: values}
}

func TestShadowRefusalsSumsEachOperationOverTheWindow(t *testing.T) {
	now := time.Date(2026, 12, 16, 4, 0, 0, 0, time.UTC)
	m := &pagedMetrics{pages: []*cloudwatch.GetMetricDataOutput{
		{MetricDataResults: []types.MetricDataResult{result("ListDatasets", 3, 2), result("GetDataBrain", 9)}, NextToken: aws.String("next")},
		{MetricDataResults: []types.MetricDataResult{result("ListDatasets", 4), result("PutDataBrief", 9)}},
	}}
	got, err := ShadowRefusals{Client: m, Stage: "dev"}.CountShadowRefusals(context.Background(), now, 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	want := []ShadowCount{{"GetDataBrain", 9}, {"ListDatasets", 9}, {"PutDataBrief", 9}}
	if len(got) != 3 || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Errorf("counts: %+v", got)
	}
	q := m.in[0]
	if !strings.Contains(aws.ToString(q.MetricDataQueries[0].Expression), `{ceap-dev/access,operation} MetricName="ShadowRefusals"', 'Sum', 604800`) ||
		aws.ToString(q.MetricDataQueries[0].Label) != "${PROP('Dim.operation')}" ||
		!q.StartTime.Equal(now.Add(-7*24*time.Hour)) || aws.ToString(m.in[1].NextToken) != "next" {
		t.Errorf("query: %+v", q)
	}
	m.err = errors.New("throttled")
	if _, err := (ShadowRefusals{Client: m, Stage: "dev"}).CountShadowRefusals(context.Background(), now, time.Hour); err == nil {
		t.Error("an error must pass")
	}
}
