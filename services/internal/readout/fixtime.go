package readout

import (
	"context"
	"fmt"
	"strconv"
)

const (
	MetricTimeToFix = "time_to_fix"
	closedOpen      = "open"
	fixTimeSQL      = `SELECT arm, count_if(success), ` +
		`coalesce(cast(approx_percentile(time_to_fix_hours, 0.5) FILTER (WHERE success) AS varchar), ''), ` +
		`coalesce(cast(approx_percentile(time_to_fix_hours, 0.9) FILTER (WHERE success) AS varchar), '') ` +
		`FROM outcomes WHERE ` + filter + ` AND final%s GROUP BY arm`
	closedSQL = `SELECT coalesce(closed_by, 'open'), count(*) FROM outcomes WHERE ` + filter + ` AND final%s GROUP BY 1`
)

type FixTime struct {
	Closed                int
	MedianHours, P90Hours *float64
}

type TimeToFix struct {
	Treated, Holdout             FixTime
	ByFix, ByRoute, ByNone, Open int
}

func parseHours(cell string) (*float64, error) {
	if cell == "" {
		return nil, nil
	}
	v, err := strconv.ParseFloat(cell, 64)
	if err != nil {
		return nil, fmt.Errorf("%w: %q: %w", ErrBadRow, cell, err)
	}
	v = round(v)
	return &v, nil
}

func parseFixTime(row Row) (string, FixTime, error) {
	if err := checkWidth(row, 4); err != nil {
		return "", FixTime{}, err
	}
	n, err := parseInts(row[1:2], 0)
	if err != nil {
		return "", FixTime{}, err
	}
	t := FixTime{Closed: n[0]}
	if t.MedianHours, err = parseHours(row[2]); err != nil {
		return "", FixTime{}, err
	}
	if t.P90Hours, err = parseHours(row[3]); err != nil {
		return "", FixTime{}, err
	}
	return row[0], t, nil
}

func readTimeToFix(ctx context.Context, q QueryRunner, params []string, extra string) (*TimeToFix, error) {
	rows, err := q.RunQuery(ctx, fmt.Sprintf(fixTimeSQL, extra), params)
	if err != nil {
		return nil, fmt.Errorf("read the time to fix: %w", err)
	}
	f := &TimeToFix{}
	for _, row := range rows {
		arm, t, err := parseFixTime(row)
		if err != nil {
			return nil, err
		}
		if arm == armHoldout {
			f.Holdout = t
		} else {
			f.Treated = t
		}
	}
	return f, countClosedBy(ctx, q, params, extra, f)
}

func countClosedBy(ctx context.Context, q QueryRunner, params []string, extra string, f *TimeToFix) error {
	rows, err := q.RunQuery(ctx, fmt.Sprintf(closedSQL, extra), params)
	if err != nil {
		return fmt.Errorf("read who closed the gaps: %w", err)
	}
	counts := map[string]*int{"fix": &f.ByFix, "route": &f.ByRoute, "none": &f.ByNone, closedOpen: &f.Open}
	for _, row := range rows {
		if err := checkWidth(row, 2); err != nil {
			return err
		}
		n, err := parseInts(row, 1)
		if err != nil {
			return err
		}
		if c := counts[row[0]]; c != nil {
			*c += n[0]
		}
	}
	return nil
}
