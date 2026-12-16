package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/lambda/types"

	"github.com/quannh0308/ceap/services/internal/act/executor/ask"
	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

type AskSender interface {
	SendAsks(ctx context.Context, runID, programID string) error
}

type Invoker interface {
	Invoke(ctx context.Context, in *lambda.InvokeInput, opts ...func(*lambda.Options)) (*lambda.InvokeOutput, error)
}

type ExecutorAsks struct {
	Client      Invoker
	ExecutorARN string
}

type askEvent struct {
	RunID     string `json:"runId"`
	Kind      string `json:"kind"`
	ProgramID string `json:"programId"`
	Event     string `json:"event"`
}

func (e *ExecutorAsks) SendAsks(ctx context.Context, runID, programID string) error {
	body, err := json.Marshal(askEvent{RunID: runID, Kind: ask.Kind, ProgramID: programID, Event: ask.EventOnline})
	if err != nil {
		return err
	}
	_, err = e.Client.Invoke(ctx, &lambda.InvokeInput{
		FunctionName: aws.String(e.ExecutorARN), InvocationType: types.InvocationTypeEvent, Payload: body,
	})
	if err != nil {
		return fmt.Errorf("invoke the ask executor for run %s: %w", runID, err)
	}
	return nil
}

func findAskAction(spec program.Spec) (program.Action, bool) {
	for i := range spec.Actions {
		if spec.Actions[i].Kind == ask.Kind {
			return spec.Actions[i], true
		}
	}
	return program.Action{}, false
}

func (c *Checker) askHolder(ctx context.Context, plan checkPlan, held store.Action) {
	a, ok := findAskAction(plan.spec)
	if !ok || c.Asks == nil {
		return
	}
	q := held
	q.ActionID, q.Kind, q.Status, q.Channel = held.ActionID+ask.HoldAskSuffix, ask.Kind, store.StatusAllowed, a.Channel
	q.Subject, q.Attempts = held.PersonKey, 0
	if _, err := c.Actions.PutActions(ctx, []store.Action{q}); err != nil {
		slog.ErrorContext(ctx, "write hold ask failed", "action", q.ActionID, "error", err)
		return
	}
	if err := c.Asks.SendAsks(ctx, q.RunID, q.ProgramID); err != nil {
		slog.ErrorContext(ctx, "send hold ask failed", "action", q.ActionID, "error", err)
	}
}
