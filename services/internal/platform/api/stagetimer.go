package api

import (
	"context"
	"log/slog"
	"strings"
	"time"
)

// stageTimer records how long each stage of a slow read takes, so its log line names where the time went.
type stageTimer struct {
	start, last time.Time
	parts       []string
}

func newStageTimer() *stageTimer {
	now := time.Now()
	return &stageTimer{start: now, last: now}
}

func (t *stageTimer) mark(stage string) {
	now := time.Now()
	t.parts = append(t.parts, stage+" "+now.Sub(t.last).Round(time.Millisecond).String())
	t.last = now
}

// log writes one line with every stage's time and the total.
func (t *stageTimer) log(ctx context.Context, what string) {
	slog.InfoContext(ctx, "read timing", "read", what, "total", time.Since(t.start).Round(time.Millisecond).String(), "stages", strings.Join(t.parts, ", "))
}
