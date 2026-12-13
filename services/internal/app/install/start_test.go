package install

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sfn"
)

type fakeSFN struct {
	in  *sfn.StartExecutionInput
	err error
}

func (f *fakeSFN) StartExecution(_ context.Context, in *sfn.StartExecutionInput, _ ...func(*sfn.Options)) (*sfn.StartExecutionOutput, error) {
	f.in = in
	return &sfn.StartExecutionOutput{}, f.err
}

func TestStarterStartsTheSagaWithTheEvent(t *testing.T) {
	t.Setenv("_X_AMZN_TRACE_ID", "Root=1-a")
	f := &fakeSFN{}
	s := Starter{Client: f, Machine: "arn:m", Now: func() time.Time { return time.UnixMilli(42) }}
	if err := s.StartInstall(context.Background(), Event{AppID: "slack-ask", Version: "1"}); err != nil {
		t.Fatal(err)
	}
	var ev Event
	_ = json.Unmarshal([]byte(aws.ToString(f.in.Input)), &ev)
	if aws.ToString(f.in.Name) != "slack-ask-42" || ev.AppID != "slack-ask" || aws.ToString(f.in.TraceHeader) != "Root=1-a" {
		t.Fatalf("%+v %+v", f.in, ev)
	}
	f.err = errors.New("x")
	if err := s.StartInstall(context.Background(), Event{AppID: "a"}); err == nil {
		t.Fatal("error lost")
	}
}
