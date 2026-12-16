package readout

import (
	"context"
	"fmt"
	"slices"
	"strconv"

	"github.com/quannh0308/ceap/services/internal/act/program"
)

const (
	kindHandOff    = "hand_off"
	WarnUnknown    = "receipts_unknown"
	deliveryStatus = `CASE WHEN r.value IS NOT NULL THEN r.value ` +
		`WHEN a.executed_at < current_timestamp - INTERVAL '%d' DAY THEN 'unknown' ELSE 'pending' END`
	deliverySQL = `SELECT %s, count(*) FROM actions a LEFT JOIN (` +
		`SELECT action_id, max_by(value, captured_at) AS value FROM results WHERE program = ? AND kind = 'hand_off' GROUP BY action_id` +
		`) r ON r.action_id = a.action_id WHERE a.program = ? AND a.kind = 'hand_off' AND NOT a.dry_run AND a.status = 'executed' ` +
		`AND CAST(a.chosen_at AS DATE) BETWEEN CAST(? AS DATE) AND CAST(? AS DATE) GROUP BY 1`
)

// Delivery counts hand-off actions by receipt; a missing receipt is pending inside the window and unknown after it.
type Delivery struct {
	HandedOff, Sent, Skipped, Failed, Unknown, Pending int
	ReceiptDays                                        int
}

func hasHandOff(p program.Spec) bool {
	return slices.ContainsFunc(p.Actions, func(a program.Action) bool { return a.Kind == kindHandOff })
}

func readDelivery(ctx context.Context, q QueryRunner, params []string, p program.Spec) (*Delivery, error) {
	if !hasHandOff(p) {
		return nil, nil
	}
	days := program.ReceiptDays(p)
	sql := fmt.Sprintf(deliverySQL, fmt.Sprintf(deliveryStatus, days))
	rows, err := q.RunQuery(ctx, sql, []string{params[0], params[0], params[1], params[2]})
	if err != nil {
		return nil, fmt.Errorf("read the hand-off receipts: %w", err)
	}
	d := &Delivery{ReceiptDays: days}
	for _, row := range rows {
		if err := checkWidth(row, 2); err != nil {
			return nil, err
		}
		n, err := strconv.Atoi(row[1])
		if err != nil {
			return nil, fmt.Errorf("%w: %q: %w", ErrBadRow, row[1], err)
		}
		d.add(row[0], n)
	}
	return d, nil
}

func (d *Delivery) add(status string, n int) {
	d.HandedOff += n
	switch status {
	case "sent":
		d.Sent += n
	case "skipped":
		d.Skipped += n
	case "failed":
		d.Failed += n
	case "pending":
		d.Pending += n
	default:
		d.Unknown += n
	}
}
