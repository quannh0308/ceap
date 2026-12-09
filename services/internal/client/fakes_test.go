package client

import (
	"context"
	"errors"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	cftypes "github.com/aws/aws-sdk-go-v2/service/cloudformation/types"
	cip "github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider"
	"github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider/types"
)

var errPrompt = errors.New("prompt closed")

type fakePrompter struct {
	lines   []string
	secrets []string
	labels  []string
}

func (p *fakePrompter) ReadLine(label string) (string, error) {
	p.labels = append(p.labels, label)
	return pop(&p.lines)
}

func (p *fakePrompter) ReadSecret(label string) (string, error) {
	p.labels = append(p.labels, label)
	return pop(&p.secrets)
}

func pop(values *[]string) (string, error) {
	if len(*values) == 0 {
		return "", errPrompt
	}
	v := (*values)[0]
	*values = (*values)[1:]
	return v, nil
}

type fakeAuth struct {
	initOut      *cip.InitiateAuthOutput
	initErr      error
	respondOut   *cip.RespondToAuthChallengeOutput
	respondErr   error
	initInput    *cip.InitiateAuthInput
	respondInput *cip.RespondToAuthChallengeInput
}

func (f *fakeAuth) InitiateAuth(_ context.Context, in *cip.InitiateAuthInput, _ ...func(*cip.Options)) (*cip.InitiateAuthOutput, error) {
	f.initInput = in
	return f.initOut, f.initErr
}

func (f *fakeAuth) RespondToAuthChallenge(_ context.Context, in *cip.RespondToAuthChallengeInput, _ ...func(*cip.Options)) (*cip.RespondToAuthChallengeOutput, error) {
	f.respondInput = in
	return f.respondOut, f.respondErr
}

func makeAuthResult(idToken string) *types.AuthenticationResultType {
	return &types.AuthenticationResultType{
		IdToken:      aws.String(idToken),
		RefreshToken: aws.String("refresh-" + idToken),
		ExpiresIn:    3600,
	}
}

type fakeStacks struct {
	outputs map[string]map[string]string
	err     error
}

func (f *fakeStacks) DescribeStacks(_ context.Context, in *cloudformation.DescribeStacksInput, _ ...func(*cloudformation.Options)) (*cloudformation.DescribeStacksOutput, error) {
	if f.err != nil {
		return nil, f.err
	}
	var outs []cftypes.Output
	for k, v := range f.outputs[aws.ToString(in.StackName)] {
		outs = append(outs, cftypes.Output{OutputKey: aws.String(k), OutputValue: aws.String(v)})
	}
	return &cloudformation.DescribeStacksOutput{Stacks: []cftypes.Stack{{Outputs: outs}}}, nil
}
