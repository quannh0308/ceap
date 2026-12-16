package readout

import (
	"context"
	"fmt"
	"math"
	"strconv"

	"github.com/quannh0308/ceap/services/internal/act/program"
)

const (
	minValueSubjects = 2
	valueSQL         = `SELECT arm, count(*), count(amount), avg(coalesce(amount, 0)), coalesce(var_samp(coalesce(amount, 0)), 0) ` +
		`FROM outcomes WHERE ` + filter + ` AND final%s GROUP BY arm`
)

type ValueArm struct {
	Subjects int
	Mean     float64
	variance float64
}

// Value is the average outcome value per subject in each arm, for example extra spend, with the difference and its 95% interval.
type Value struct {
	Treated, Holdout ValueArm
	Diff             float64
	CI95             [2]float64
	WindowDays       int
}

func parseValueRow(row Row) (arm string, stats ValueArm, withValue int, err error) {
	if err := checkWidth(row, 5); err != nil {
		return "", ValueArm{}, 0, err
	}
	n, err := parseInts(row[:3], 1)
	if err != nil {
		return "", ValueArm{}, 0, err
	}
	var f [2]float64
	for i, cell := range row[3:] {
		if f[i], err = strconv.ParseFloat(cell, 64); err != nil {
			return "", ValueArm{}, 0, fmt.Errorf("%w: %q: %w", ErrBadRow, cell, err)
		}
	}
	return row[0], ValueArm{Subjects: n[0], Mean: round(f[0]), variance: f[1]}, n[1], nil
}

func readValue(ctx context.Context, q QueryRunner, params []string, extra string, p program.Spec) (*Value, error) {
	if p.Success != program.MetricOutcomeQuery {
		return nil, nil
	}
	rows, err := q.RunQuery(ctx, fmt.Sprintf(valueSQL, extra), params)
	if err != nil {
		return nil, fmt.Errorf("read the outcome value: %w", err)
	}
	arms, valued := map[string]ValueArm{}, 0
	for _, row := range rows {
		arm, stats, withValue, err := parseValueRow(row)
		if err != nil {
			return nil, err
		}
		arms[arm], valued = stats, valued+withValue
	}
	return buildValue(arms[armTreated], arms[armHoldout], valued, p), nil
}

func buildValue(t, h ValueArm, valued int, p program.Spec) *Value {
	if valued == 0 || t.Subjects < minValueSubjects || h.Subjects < minValueSubjects {
		return nil
	}
	d := t.Mean - h.Mean
	se := math.Sqrt(t.variance/float64(t.Subjects) + h.variance/float64(h.Subjects))
	v := &Value{Treated: t, Holdout: h, Diff: round(d), CI95: [2]float64{round(d - z95*se), round(d + z95*se)}}
	if p.Outcome != nil {
		v.WindowDays = p.Outcome.WindowDays
	}
	return v
}
