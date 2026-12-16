package install

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sfn"

	"github.com/quannh0308/ceap/services/internal/platform/obs"
)

type StepFunctionsAPI interface {
	StartExecution(ctx context.Context, in *sfn.StartExecutionInput, opts ...func(*sfn.Options)) (*sfn.StartExecutionOutput, error)
}

type Starter struct {
	Client  StepFunctionsAPI
	Machine string
	Now     func() time.Time
}

func (s Starter) StartInstall(ctx context.Context, ev Event) error {
	body, err := json.Marshal(ev)
	if err != nil {
		return fmt.Errorf("encode install %s: %w", ev.AppID, err)
	}
	name := ev.AppID + "-" + strconv.FormatInt(s.Now().UnixMilli(), 10)
	in := &sfn.StartExecutionInput{StateMachineArn: aws.String(s.Machine), Name: aws.String(name), Input: aws.String(string(body))}
	if header := obs.LambdaHeader(ctx); header != "" {
		in.TraceHeader = aws.String(header)
	}
	if _, err := s.Client.StartExecution(ctx, in); err != nil {
		return fmt.Errorf("start install %s: %w", ev.AppID, err)
	}
	return nil
}
