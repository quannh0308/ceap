package dataset

import (
	"context"
	"fmt"
	"slices"
	"strconv"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/athena"

	"github.com/quannh0308/ceap/services/internal/ingest/personal"
)

const HashSuffix = "__h"

const personalQuery = `SELECT column_name, kind, reason, normaliser
FROM "%s"."ceap"."personal_columns"
WHERE dataset_id = ? AND dataset_version = ?
ORDER BY column_name`

type PersonalReader interface {
	ReadPersonal(ctx context.Context, id string, version int) ([]personal.Finding, error)
}

func (r *AthenaProfileReader) ReadPersonal(ctx context.Context, id string, version int) ([]personal.Finding, error) {
	if err := ValidateDatasetID(id); err != nil {
		return nil, err
	}
	start, err := r.client.StartQueryExecution(ctx, &athena.StartQueryExecutionInput{
		QueryString:         aws.String(fmt.Sprintf(personalQuery, r.catalog)),
		WorkGroup:           aws.String(r.workgroup),
		ExecutionParameters: []string{"'" + id + "'", strconv.Itoa(version)},
	})
	if err != nil {
		return nil, fmt.Errorf("start personal query: %w: %w", ErrQueryFailed, err)
	}
	queryID := aws.ToString(start.QueryExecutionId)
	if err := r.waitForQuery(ctx, queryID); err != nil {
		return nil, err
	}
	rows, err := collectRows(ctx, r.client, queryID)
	if err != nil {
		return nil, err
	}
	var found []personal.Finding
	for _, row := range rows[min(1, len(rows)):] {
		if len(row.Data) != 4 {
			return nil, fmt.Errorf("personal query %s: %d columns: %w", queryID, len(row.Data), ErrQueryFailed)
		}
		cell := func(i int) string { return aws.ToString(row.Data[i].VarCharValue) }
		found = append(found, personal.Finding{Column: cell(0) + HashSuffix, Kind: cell(1), Reason: cell(2), Normaliser: cell(3)})
	}
	return found, nil
}

func (d ProposeDeps) readPersonal(ctx context.Context, v Dataset) []personal.Finding {
	if d.Personal == nil {
		return nil
	}
	found, err := d.Personal.ReadPersonal(ctx, v.ID, v.Version)
	if err != nil {
		d.Logger.WarnContext(ctx, "read personal columns", "dataset", v.ID, "error", err)
		return nil
	}
	return found
}

func applyPersonal(s *Schema, found []personal.Finding) {
	s.Personal = slices.Clone(found)
	for _, f := range found {
		s.PIIColumns = appendUnique(s.PIIColumns, f.Column)
	}
}

func keepConfirmedPersonal(found []personal.Finding, confirmed []string) []personal.Finding {
	return slices.DeleteFunc(slices.Clone(found), func(f personal.Finding) bool { return !slices.Contains(confirmed, f.Column) })
}
