package arbiter

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/google/go-cmp/cmp"
	"pgregory.net/rapid"

	"github.com/quannh0308/ceap/services/internal/platform/store"
)

func buildFix(id, subject string, budget map[string]float64) Pending {
	return Pending{
		Action:   store.Action{RunID: "r1", ActionID: id, ProgramID: "data-fix", Subject: subject, Kind: KindFix},
		Spec:     buildSpec(budget),
		Priority: 60,
	}
}

func TestRerunKeys(t *testing.T) {
	cases := []struct {
		budget map[string]float64
		want   []BudgetKey
	}{
		{nil, []BudgetKey{{PK: RerunsRunningPK, Cap: 2}, {PK: RerunsPerDayPK, Cap: 10}}},
		{map[string]float64{"job_reruns_concurrent": 1, "job_reruns_per_day": 4}, []BudgetKey{{PK: RerunsRunningPK, Cap: 1}, {PK: RerunsPerDayPK, Cap: 4}}},
		{map[string]float64{"job_reruns_concurrent": 9, "job_reruns_per_day": 90}, []BudgetKey{{PK: RerunsRunningPK, Cap: 2}, {PK: RerunsPerDayPK, Cap: 10}}},
	}
	for _, tc := range cases {
		if diff := cmp.Diff(tc.want, RerunKeys(buildSpec(tc.budget))); diff != "" {
			t.Fatal(diff)
		}
	}
	if RunningRerunKey().PK != RerunsRunningPK {
		t.Fatal("the running key is the shared concurrent key")
	}
}

func TestFixesDeferWithRerunBudgetFull(t *testing.T) {
	m := newMemBudgets()
	batch := []Pending{buildFix("a1", "d1", nil), buildFix("a2", "d2", nil), buildFix("a3", "d3", nil)}
	got, err := ArbitrateBatch(context.Background(), m, "2026-12-10", batch)
	if err != nil {
		t.Fatal(err)
	}
	statuses := []string{got[0].Status, got[1].Status, got[2].Status}
	if diff := cmp.Diff([]string{store.StatusAllowed, store.StatusAllowed, store.StatusDeferred}, statuses); diff != "" {
		t.Fatal(diff)
	}
	if got[2].Full != ReasonRerunsFull {
		t.Fatalf("full = %q", got[2].Full)
	}
	if err := m.Release(context.Background(), "2026-12-10", []BudgetKey{RunningRerunKey()}); err != nil {
		t.Fatal(err)
	}
	next, err := ArbitrateBatch(context.Background(), m, "2026-12-10", []Pending{buildFix("a4", "d3", nil)})
	if err != nil || next[0].Status != store.StatusAllowed {
		t.Fatalf("next = %+v, err %v", next, err)
	}
}

func TestDynamoReleaseDecrementsWithAFloor(t *testing.T) {
	f := &fakeDynamo{}
	if err := NewDynamoBudgets(f, "tbl").Release(context.Background(), "2026-12-10", []BudgetKey{RunningRerunKey()}); err != nil {
		t.Fatal(err)
	}
	u := f.transact.TransactItems[0].Update
	if aws.ToString(u.UpdateExpression) != "ADD #used :minus" || aws.ToString(u.ConditionExpression) != "#used > :zero" {
		t.Fatalf("update = %s if %s", aws.ToString(u.UpdateExpression), aws.ToString(u.ConditionExpression))
	}
	if u.Key["pk"].(*types.AttributeValueMemberS).Value != "BUDGET#shared#job_reruns_concurrent" {
		t.Fatalf("key = %v", u.Key["pk"])
	}
	f.txErr = &types.TransactionCanceledException{}
	if err := NewDynamoBudgets(f, "tbl").Release(context.Background(), "2026-12-10", []BudgetKey{RunningRerunKey()}); err != nil {
		t.Fatalf("an empty counter is not an error: %v", err)
	}
	f.txErr = errors.New("boom")
	if err := NewDynamoBudgets(f, "tbl").Release(context.Background(), "2026-12-10", nil); err == nil {
		t.Fatal("want an error")
	}
}

func TestPropertyRerunCountersNeverExceedCaps(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		m, day, started, n := newMemBudgets(), "2026-12-10", 0, 0
		for range rapid.IntRange(1, 25).Draw(t, "steps") {
			if rapid.Bool().Draw(t, "release") {
				_ = m.Release(context.Background(), day, []BudgetKey{RunningRerunKey()})
				continue
			}
			n++
			got, err := ArbitrateBatch(context.Background(), m, day, []Pending{buildFix(fmt.Sprintf("a%d", n), "d", nil)})
			if err != nil {
				t.Fatal(err)
			}
			if got[0].Status == store.StatusAllowed {
				started++
			}
			if m.used[RerunsRunningPK+day] > DefaultRerunsCap || started > DefaultRerunsDay {
				t.Fatalf("running %d, started %d", m.used[RerunsRunningPK+day], started)
			}
		}
	})
}
