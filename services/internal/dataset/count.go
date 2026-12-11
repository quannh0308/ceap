package dataset

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/athena"
)

const countQuery = `SELECT count(*)%s FROM "%s"."ceap"."ds_%s" WHERE _dataset_version = ?`

type RuleCounter interface {
	CountMatches(ctx context.Context, d Dataset, rules []string) (rows int64, matches []int64, err error)
}

type AthenaRuleCounter struct {
	reader *AthenaProfileReader
}

func NewAthenaRuleCounter(client AthenaAPI, workgroup, catalog string, sleep func(context.Context, time.Duration) error) *AthenaRuleCounter {
	return &AthenaRuleCounter{reader: NewAthenaProfileReader(client, workgroup, catalog, sleep)}
}

func (c *AthenaRuleCounter) CountMatches(ctx context.Context, d Dataset, rules []string) (rows int64, matches []int64, err error) {
	rows, matches, err = c.countAll(ctx, d, rules)
	if err == nil || len(rules) < 2 {
		return rows, matches, err
	}
	matches = make([]int64, len(rules))
	for i, rule := range rules {
		n, one, failed := c.countAll(ctx, d, []string{rule})
		if failed != nil {
			matches[i] = -1
			continue
		}
		rows, matches[i] = n, one[0]
	}
	return rows, matches, nil
}

func (c *AthenaRuleCounter) countAll(ctx context.Context, d Dataset, rules []string) (rows int64, matches []int64, err error) {
	if err := ValidateDatasetID(d.ID); err != nil {
		return 0, nil, err
	}
	var sums strings.Builder
	for _, rule := range rules {
		sums.WriteString(", count_if(" + rule + ")")
	}
	r := c.reader
	start, err := r.client.StartQueryExecution(ctx, &athena.StartQueryExecutionInput{
		QueryString:         aws.String(fmt.Sprintf(countQuery, sums.String(), r.catalog, d.ID)),
		WorkGroup:           aws.String(r.workgroup),
		ExecutionParameters: []string{strconv.Itoa(d.Version)},
	})
	if err != nil {
		return 0, nil, fmt.Errorf("start count query: %w: %w", ErrQueryFailed, err)
	}
	queryID := aws.ToString(start.QueryExecutionId)
	if err := r.waitForQuery(ctx, queryID); err != nil {
		return 0, nil, err
	}
	out, err := collectRows(ctx, r.client, queryID)
	if err != nil || len(out) < 2 || len(out[1].Data) != len(rules)+1 {
		return 0, nil, fmt.Errorf("count query %s: no result row: %w", queryID, ErrQueryFailed)
	}
	counts := make([]int64, len(rules)+1)
	for i, cell := range out[1].Data {
		if counts[i], err = strconv.ParseInt(aws.ToString(cell.VarCharValue), 10, 64); err != nil {
			return 0, nil, fmt.Errorf("count query %s: %w: %w", queryID, ErrQueryFailed, err)
		}
	}
	return counts[0], counts[1:], nil
}
