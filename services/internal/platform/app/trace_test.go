package app

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/lambda"

	"github.com/quannh0308/ceap/services/internal/platform/obs"
)

func TestInvokeLambdaSendsTheTraceHeader(t *testing.T) {
	t.Setenv("_X_AMZN_TRACE_ID", "")
	fl := &fakeLambda{out: &lambda.InvokeOutput{Payload: []byte(`{}`)}}
	ctx := obs.WithTrace(context.Background(), "1-abc")
	if _, err := (Caller{Lambda: fl}).InvokeApp(ctx, Target{Runtime: TargetLambda, Name: "fn"}, call); err != nil {
		t.Fatal(err)
	}
	var ev LambdaEvent
	_ = json.Unmarshal(fl.in.Payload, &ev)
	if ev.Headers[obs.TraceHeader] != "1-abc" {
		t.Fatalf("headers %v", ev.Headers)
	}
	if _, err := (Caller{Lambda: fl}).InvokeApp(context.Background(), Target{Runtime: TargetLambda, Name: "fn"}, call); err != nil {
		t.Fatal(err)
	}
	var bare LambdaEvent
	_ = json.Unmarshal(fl.in.Payload, &bare)
	if _, ok := bare.Headers[obs.TraceHeader]; ok {
		t.Fatalf("untraced call sent %v", bare.Headers)
	}
}
