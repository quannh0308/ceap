package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	awslambda "github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/sfn"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/recipeevents"
	"github.com/quannh0308/ceap/services/internal/models/recipelists"
	"github.com/quannh0308/ceap/services/internal/platform/api"
)

type recipeFlows struct {
	client   *sfn.Client
	machines map[string]string
}

func (f recipeFlows) StartFlow(ctx context.Context, in mr.FlowInput) error {
	arn, ok := f.machines[in.Flow]
	if !ok {
		return fmt.Errorf("no state machine for the %s flow", in.Flow)
	}
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	_, err = f.client.StartExecution(ctx, &sfn.StartExecutionInput{StateMachineArn: aws.String(arn), Name: aws.String(in.RunID), Input: aws.String(string(body))})
	if err != nil {
		return fmt.Errorf("start the %s flow of %s: %w", in.Flow, in.RecipeID, err)
	}
	return nil
}

type recipeOutputs struct {
	client *s3.Client
	bucket string
}

func (o recipeOutputs) ReadOutput(ctx context.Context, key string) ([]byte, error) {
	out, err := o.client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(o.bucket), Key: aws.String(key)})
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", key, err)
	}
	defer out.Body.Close()
	return io.ReadAll(io.LimitReader(out.Body, 4<<20))
}

type invoker interface {
	Invoke(ctx context.Context, in *awslambda.InvokeInput, opts ...func(*awslambda.Options)) (*awslambda.InvokeOutput, error)
}

// recipeEvents calls the reactive lane function and waits for its answer.
type recipeEvents struct {
	client   invoker
	function string
}

type eventAnswer struct {
	recipeevents.Result
	Error string `json:"error"`
	Kind  string `json:"kind"`
}

func (e recipeEvents) PostEvent(ctx context.Context, family, recipeID string, ev recipeevents.Event) (recipeevents.Result, error) {
	body, err := json.Marshal(map[string]any{"family": family, "recipeId": recipeID, "event": ev})
	if err != nil {
		return recipeevents.Result{}, err
	}
	out, err := e.client.Invoke(ctx, &awslambda.InvokeInput{FunctionName: aws.String(e.function), Payload: body})
	if err != nil {
		return recipeevents.Result{}, fmt.Errorf("call the reactive lane: %w", err)
	}
	if out.FunctionError != nil {
		return recipeevents.Result{}, fmt.Errorf("the reactive lane failed: %s", out.Payload)
	}
	var a eventAnswer
	if err := json.Unmarshal(out.Payload, &a); err != nil {
		return recipeevents.Result{}, fmt.Errorf("read the reactive lane's answer: %w", err)
	}
	switch a.Kind {
	case "bad_event":
		return a.Result, fmt.Errorf("%w: %s", recipeevents.ErrBadEvent, a.Error)
	case "not_found":
		return a.Result, fmt.Errorf("%w: %s", recipeevents.ErrNotFound, a.Error)
	}
	return a.Result, nil
}

func buildRecipeDeps(awsCfg aws.Config, db *dynamodb.Client, table, bucket, machines, eventsFunction string) api.RecipeDeps {
	var arns map[string]string
	if machines == "" || json.Unmarshal([]byte(machines), &arns) != nil {
		return api.RecipeDeps{}
	}
	objects := s3.NewFromConfig(awsCfg)
	st := mr.NewStore(db, objects, table, bucket)
	st.PostMoveHooks = append(st.PostMoveHooks, mr.SyncAfterMove(awslambda.NewFromConfig(awsCfg), os.Getenv("CEAP_REGISTRY_SYNC_FUNCTION")),
		mr.EndpointsAfterMove(awslambda.NewFromConfig(awsCfg), os.Getenv("CEAP_ENDPOINTS_FUNCTION")))
	return api.RecipeDeps{Store: st, Flows: recipeFlows{client: sfn.NewFromConfig(awsCfg), machines: arns},
		Outputs: recipeOutputs{client: objects, bucket: bucket}, Lists: recipelists.New(db, table), Events: buildRecipeEvents(awsCfg, eventsFunction)}
}

func buildRecipeEvents(awsCfg aws.Config, function string) api.RecipeEvents {
	if function == "" {
		return nil
	}
	return recipeEvents{client: awslambda.NewFromConfig(awsCfg), function: function}
}
