package candidate

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/quannh0308/ceap/services/internal/act/chooser"
	"github.com/quannh0308/ceap/services/internal/act/program"
)

type fakeDynamo struct {
	items map[string]map[string]types.AttributeValue
	order []string
	err   error
}

func newFakeDynamo() *fakeDynamo {
	return &fakeDynamo{items: map[string]map[string]types.AttributeValue{}}
}

func keyOf(m map[string]types.AttributeValue) string {
	return m["pk"].(*types.AttributeValueMemberS).Value + "|" + m["sk"].(*types.AttributeValueMemberS).Value
}

func (f *fakeDynamo) PutItem(_ context.Context, in *dynamodb.PutItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error) {
	if f.err != nil {
		return nil, f.err
	}
	k := keyOf(in.Item)
	if _, ok := f.items[k]; ok && in.ConditionExpression != nil {
		return nil, &types.ConditionalCheckFailedException{}
	}
	if _, ok := f.items[k]; !ok {
		f.order = append(f.order, k)
	}
	f.items[k] = in.Item
	return &dynamodb.PutItemOutput{}, nil
}

func (f *fakeDynamo) Query(_ context.Context, in *dynamodb.QueryInput, _ ...func(*dynamodb.Options)) (*dynamodb.QueryOutput, error) {
	if f.err != nil {
		return nil, f.err
	}
	pk := in.ExpressionAttributeValues[":pk"].(*types.AttributeValueMemberS).Value
	var out []map[string]types.AttributeValue
	for _, k := range f.order {
		if strings.HasPrefix(k, pk+"|") {
			out = append(out, f.items[k])
		}
	}
	return &dynamodb.QueryOutput{Items: out}, nil
}

func catalogSpec() program.Spec {
	return program.Spec{Program: "catalog-fill", Actions: []program.Action{
		{Kind: "auto_fill", Method: "lookup_same_key"},
		{Kind: "enrich", Method: "app:rag-enrich/grounded"},
		{Kind: "ask"},
	}}
}

func catalogPreview(enrichCorrect int) chooser.Preview {
	return chooser.Preview{
		Autofill: &chooser.AutofillSummary{Masked: []chooser.MaskedCheck{{Field: "description", Masked: 100, Filled: 90, Correct: 85}}},
		Enrich: &chooser.EnrichSummary{CostPerCallUSD: 0.00003,
			Masked: []chooser.MaskedCheck{{Field: "description", Masked: 20, Filled: 20, Correct: enrichCorrect}}},
	}
}

func TestRecordMakesTheFirstMethodChampionAndGatesTheNext(t *testing.T) {
	db := newFakeDynamo()
	reg := NewRegistry(db, "state")
	ctx := context.Background()
	cands := FromPreview(catalogSpec(), "2026-12-13", catalogPreview(0))
	if len(cands) != 2 || cands[1].ID != "enrich:app:rag-enrich/grounded" || cands[1].EvalSet != "catalog-fill/2026-12-13/description" {
		t.Fatalf("candidates %+v", cands)
	}
	got, err := Record(ctx, reg, cands, "2026-12-13T10:00:00Z")
	if err != nil {
		t.Fatal(err)
	}
	if got[0].Status != StatusChampion || got[1].Status != StatusOfflineFailed {
		t.Fatalf("statuses %s %s", got[0].Status, got[1].Status)
	}
	board, err := reg.ReadBoard(ctx, "catalog-fill")
	if err != nil {
		t.Fatal(err)
	}
	if board.Champions[KindFillMethod] != "auto_fill:lookup_same_key" || len(board.Sets) != 1 || len(board.Candidates) != 2 {
		t.Fatalf("board %+v", board)
	}
	if c := board.ChampionOf(KindFillMethod); c == nil || c.Scorecard.Value != 0.85 {
		t.Fatalf("champion %+v", c)
	}
	again, err := Record(ctx, reg, cands, "2026-12-14T10:00:00Z")
	if err != nil || again[0].Status != StatusChampion || again[0].Reason != "current champion, rescored" {
		t.Fatalf("rescore %+v %v", again, err)
	}
	board, _ = reg.ReadBoard(ctx, "catalog-fill")
	if board.Sets[0].FrozenAt != "2026-12-13T10:00:00Z" {
		t.Fatalf("set changed after freeze: %+v", board.Sets[0])
	}
	if _, err := board.Find("nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("find %v", err)
	}
}

func TestRecordGatesOnAccuracyAndTheDailySpendCap(t *testing.T) {
	spec := catalogSpec()
	spec.Arbitration.Budget = map[string]float64{program.SpendBudgetKey: 0.05}
	tests := []struct {
		name     string
		eligible int
		want     string
	}{
		{"fits the cap", 1000, StatusOfflinePassed},
		{"over the cap", 2000, StatusOfflineFailed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := catalogPreview(20)
			p.Autofill.Masked[0].Correct = 10
			p.EligibleGaps = tt.eligible
			got, err := Record(context.Background(), NewRegistry(newFakeDynamo(), "state"), FromPreview(spec, "2026-12-13", p), "t")
			if err != nil || got[1].Status != tt.want {
				t.Fatalf("got %+v %v", got, err)
			}
		})
	}
}

func TestRecordWithNoChecksOrSmallSetsAndErrors(t *testing.T) {
	ctx := context.Background()
	if got, err := Record(ctx, nil, nil, "t"); got != nil || err != nil {
		t.Fatalf("empty %v %v", got, err)
	}
	if got := FromPreview(catalogSpec(), "d", chooser.Preview{}); len(got) != 0 {
		t.Fatalf("no checks %v", got)
	}
	reg := NewRegistry(newFakeDynamo(), "state")
	small := []Candidate{{Program: "p", Kind: KindFillMethod, ID: "a", EvalSet: "s", Scorecard: Scorecard{Rows: 3}}}
	got, err := Record(ctx, reg, small, "t")
	if err != nil || got[0].Status != StatusScored {
		t.Fatalf("small %+v %v", got, err)
	}
	failing := newFakeDynamo()
	failing.err = errors.New("boom")
	if _, err := Record(ctx, NewRegistry(failing, "state"), small, "t"); err == nil {
		t.Fatal("want error")
	}
	if _, err := NewRegistry(failing, "state").FreezeSet(ctx, "p", EvalSet{ID: "s"}); err == nil {
		t.Fatal("want freeze error")
	}
	if err := NewRegistry(failing, "state").SetChampion(ctx, "p", "k", "i", "t"); err == nil {
		t.Fatal("want champion error")
	}
	if err := NewRegistry(failing, "state").PutCandidate(ctx, small[0]); err == nil {
		t.Fatal("want put error")
	}
}
