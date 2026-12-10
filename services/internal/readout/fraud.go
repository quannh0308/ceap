package readout

import (
	"context"
	"fmt"
	"strconv"
)

const (
	MetricLoss   = "loss_vs_holdout"
	perPayments  = 1000
	answerOK     = "confirm"
	answerDeny   = "deny"
	answerExpire = "timeout"
	lossSQL      = `SELECT arm, count(*), coalesce(sum(CASE WHEN fraud_confirmed AND NOT success THEN amount ELSE 0 END), 0), ` +
		`count_if(success AND NOT coalesce(fraud_confirmed, false)) FROM outcomes WHERE ` + filter + ` AND final%s GROUP BY arm`
	holdsSQL = `SELECT value, count(*) FROM results WHERE program = ? AND kind = 'hold' AND ` +
		`CAST(captured_at AS DATE) BETWEEN CAST(? AS DATE) AND CAST(? AS DATE) GROUP BY value`
)

type LossStats struct {
	Payments                     int
	LossPer1000, FrictionPer1000 float64
}

type Fraud struct {
	Treated, Holdout         LossStats
	Released, Kept, TimedOut int
}

func scalePer1000(v float64, n int) float64 {
	if n == 0 {
		return 0
	}
	return round(v * perPayments / float64(n))
}

func parseLoss(row Row) (string, LossStats, error) {
	if err := checkWidth(row, 4); err != nil {
		return "", LossStats{}, err
	}
	n, err := parseInts(Row{row[1], row[3]}, 0)
	if err != nil {
		return "", LossStats{}, err
	}
	loss, err := strconv.ParseFloat(row[2], 64)
	if err != nil {
		return "", LossStats{}, fmt.Errorf("%w: %q: %w", ErrBadRow, row[2], err)
	}
	return row[0], LossStats{Payments: n[0], LossPer1000: scalePer1000(loss, n[0]), FrictionPer1000: scalePer1000(float64(n[1]), n[0])}, nil
}

func readFraud(ctx context.Context, q QueryRunner, params []string, extra string) (*Fraud, error) {
	rows, err := q.RunQuery(ctx, fmt.Sprintf(lossSQL, extra), params)
	if err != nil {
		return nil, fmt.Errorf("read the loss: %w", err)
	}
	f := &Fraud{}
	for _, row := range rows {
		arm, stats, err := parseLoss(row)
		if err != nil {
			return nil, err
		}
		if arm == armHoldout {
			f.Holdout = stats
		} else {
			f.Treated = stats
		}
	}
	return f, countHolds(ctx, q, params[:3], f)
}

func countHolds(ctx context.Context, q QueryRunner, params []string, f *Fraud) error {
	rows, err := q.RunQuery(ctx, holdsSQL, params)
	if err != nil {
		return fmt.Errorf("read the hold results: %w", err)
	}
	counts := map[string]*int{answerOK: &f.Released, answerDeny: &f.Kept, answerExpire: &f.TimedOut}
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
