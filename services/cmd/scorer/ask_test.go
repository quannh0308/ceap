package main

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/lambda/types"

	"github.com/quannh0308/ceap/services/internal/platform/store"
)

type fakeAsks struct {
	runs []string
	err  error
}

func (f *fakeAsks) SendAsks(_ context.Context, runID, _ string) error {
	f.runs = append(f.runs, runID)
	return f.err
}

type fakeInvoker struct {
	in  *lambda.InvokeInput
	err error
}

func (f *fakeInvoker) Invoke(_ context.Context, in *lambda.InvokeInput, _ ...func(*lambda.Options)) (*lambda.InvokeOutput, error) {
	f.in = in
	return &lambda.InvokeOutput{}, f.err
}

func TestCheckPaymentAsksTheAccountHolder(t *testing.T) {
	c, state := newTestChecker(t)
	asks := &fakeAsks{}
	c.Asks = asks
	d, err := c.CheckPayment(context.Background(), "fraud-check", fraudPayment(findSubject("treated")))
	if err != nil || d.ActionId == nil {
		t.Fatalf("decision %+v, err %v", d, err)
	}
	q := state.actions[*d.ActionId+"-ask"]
	if q.Kind != "ask" || q.Status != store.StatusAllowed || q.Channel != "push" || q.Subject != "C-55120" || len(asks.runs) != 1 {
		t.Fatalf("ask %+v, sends %v", q, asks.runs)
	}
}

func TestCheckPaymentKeepsTheHoldWhenTheAskFails(t *testing.T) {
	c, state := newTestChecker(t)
	c.Asks = &fakeAsks{err: errors.New("boom")}
	d, err := c.CheckPayment(context.Background(), "fraud-check", fraudPayment(findSubject("treated")))
	if err != nil || d.Decision != "hold" || state.actions[*d.ActionId].Status != "held" {
		t.Fatalf("decision %+v, err %v", d, err)
	}
}

func TestExecutorAsksInvokesTheExecutorAsync(t *testing.T) {
	inv := &fakeInvoker{}
	e := &ExecutorAsks{Client: inv, ExecutorARN: "arn:exec"}
	if err := e.SendAsks(context.Background(), "online-2026-12-01", "fraud-check"); err != nil {
		t.Fatal(err)
	}
	var got askEvent
	if err := json.Unmarshal(inv.in.Payload, &got); err != nil || got.Event != "online" || got.Kind != "ask" || got.ProgramID != "fraud-check" {
		t.Fatalf("event %+v, err %v", got, err)
	}
	if inv.in.InvocationType != types.InvocationTypeEvent || *inv.in.FunctionName != "arn:exec" {
		t.Fatalf("input %+v", inv.in)
	}
	inv.err = errors.New("boom")
	if err := e.SendAsks(context.Background(), "r", "p"); err == nil {
		t.Fatal("a failed invoke must fail")
	}
}
