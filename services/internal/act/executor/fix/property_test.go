package fix

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/quannh0308/ceap/services/internal/platform/store"
)

type crashingAttempts struct {
	*memAttempts
	crash bool
}

func (c *crashingAttempts) MoveAttempt(ctx context.Context, a store.FixAttempt, from, was string) (bool, error) {
	if c.crash && a.State == store.FixRunning {
		return false, errors.New("crash before the run id was saved")
	}
	return c.memAttempts.MoveAttempt(ctx, a, from, was)
}

func TestPropertyAtMostOneRunPerAttempt(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		db, glue := &crashingAttempts{memAttempts: newMemAttempts()}, newFakeGlue()
		now := t0
		for i := range rapid.IntRange(1, 30).Draw(t, "calls") {
			db.crash = rapid.Bool().Draw(t, "crash")
			now = now.Add(time.Duration(rapid.IntRange(0, 600).Draw(t, "seconds")) * time.Second)
			a := sampleAction(fmt.Sprintf("a%d", i))
			a.Attempt = rapid.IntRange(1, 2).Draw(t, "attempt")
			_, _ = RunFix(context.Background(), db, glue, a, now)
		}
		if len(glue.args) > len(db.items) {
			t.Fatalf("%d runs for %d attempts", len(glue.args), len(db.items))
		}
		for _, item := range db.items {
			if n := len(glue.runs[item.Job+"/"+item.ActionID]); n > 1 {
				t.Fatalf("attempt %d started %d runs", item.Attempt, n)
			}
		}
	})
}
