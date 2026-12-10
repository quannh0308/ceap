package result

import "time"

const TimestampLayout = "2006-01-02T15:04:05.000Z"

type Row struct {
	ResultID   string   `json:"result_id"`
	RunID      string   `json:"run_id"`
	ActionID   string   `json:"action_id"`
	Program    string   `json:"program"`
	GapID      string   `json:"gap_id"`
	Subject    string   `json:"subject"`
	Field      string   `json:"field"`
	Kind       string   `json:"kind"`
	Value      string   `json:"value"`
	Source     string   `json:"source"`
	Confidence *float64 `json:"confidence"`
	CapturedAt string   `json:"captured_at"`
}

func FormatTime(t time.Time) string { return t.UTC().Format(TimestampLayout) }
