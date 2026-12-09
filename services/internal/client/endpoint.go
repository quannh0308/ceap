package client

import (
	"context"
	"errors"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
)

var ErrMissingOutput = errors.New("missing stack output")

type StackDescriber interface {
	DescribeStacks(ctx context.Context, in *cloudformation.DescribeStacksInput, opts ...func(*cloudformation.Options)) (*cloudformation.DescribeStacksOutput, error)
}

type Endpoint struct {
	APIURL   string
	ClientID string
}

func ResolveEndpoint(ctx context.Context, cf StackDescriber, stage string) (Endpoint, error) {
	apiURL, err := readOutput(ctx, cf, "ceap-"+stage+"-control", "ApiUrl")
	if err != nil {
		return Endpoint{}, err
	}
	clientID, err := readOutput(ctx, cf, "ceap-"+stage+"-foundation", "UserPoolClientId")
	if err != nil {
		return Endpoint{}, err
	}
	return Endpoint{APIURL: apiURL, ClientID: clientID}, nil
}

func readOutput(ctx context.Context, cf StackDescriber, stack, key string) (string, error) {
	out, err := cf.DescribeStacks(ctx, &cloudformation.DescribeStacksInput{StackName: aws.String(stack)})
	if err != nil {
		return "", fmt.Errorf("describe stack %s: %w", stack, err)
	}
	for i := range out.Stacks {
		for _, o := range out.Stacks[i].Outputs {
			if aws.ToString(o.OutputKey) == key {
				return aws.ToString(o.OutputValue), nil
			}
		}
	}
	return "", fmt.Errorf("%w %s on stack %s", ErrMissingOutput, key, stack)
}
