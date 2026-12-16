package hold

import (
	"context"
	"fmt"
	"testing"

	"github.com/quannh0308/ceap/services/internal/platform/store"
	"pgregory.net/rapid"
)

func applyStep(t *rapid.T, deps Deps, results fakeResults, ids []string) {
	id := rapid.SampledFrom(ids).Draw(t, "action")
	ctx := context.Background()
	switch rapid.SampledFrom([]string{"execute", "confirm", "deny", "timeout", "release", "keep"}).Draw(t, "step") {
	case "execute":
		a, _ := deps.Actions.GetAction(ctx, "r1", id)
		_, _ = ExecuteHold(ctx, deps, a)
	case "confirm":
		storeOnce(results, id, store.Result{Kind: "answer", Answer: AnswerConfirm})
	case "deny":
		storeOnce(results, id, store.Result{Kind: "answer", Answer: AnswerDeny})
	case "timeout":
		storeOnce(results, id, store.Result{Kind: ResultTimeout})
	case "release":
		_, _ = ReleaseHold(ctx, deps, "r1", id)
	case "keep":
		_, _ = KeepHold(ctx, deps, "r1", id)
	}
}

func storeOnce(results fakeResults, id string, r store.Result) {
	if _, ok := results[id]; !ok {
		results[id] = r
	}
}

func TestAHoldIsNeverReleasedWithoutAResult(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(1, 4).Draw(t, "holds")
		actions, results := &fakeActions{items: map[string]store.Action{}}, fakeResults{}
		ids := make([]string, n)
		for i := range ids {
			ids[i] = fmt.Sprintf("a%d", i)
			a := allowedHold(ids[i])
			a.RunID = "r1"
			actions.items[ids[i]] = a
		}
		deps, _ := buildDeps(actions, results, &fakeHook{})
		steps := rapid.IntRange(1, 30).Draw(t, "steps")
		for range steps {
			applyStep(t, deps, results, ids)
			for id, a := range actions.items {
				r, ok := results[id]
				if a.Status == StatusReleased && (!ok || r.Answer == AnswerDeny) {
					t.Fatalf("action %s released with result %+v (found %v)", id, r, ok)
				}
			}
		}
	})
}
