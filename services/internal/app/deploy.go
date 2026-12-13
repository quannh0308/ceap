package app

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	cfntypes "github.com/aws/aws-sdk-go-v2/service/cloudformation/types"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"
	smtypes "github.com/aws/aws-sdk-go-v2/service/secretsmanager/types"
)

const (
	SecretRecoveryDays = 7
	TemplateFile       = "template.json"
	HandlerFile        = "handler.zip"
	StackCreating      = "CREATE_IN_PROGRESS"
	scheduledForDelete = "scheduled for deletion"
	StackGone          = "DELETE_COMPLETE"
)

var ErrInstallFailed = errors.New("the app stack could not be created")

func NewSigningKey() string {
	return rand.Text() + rand.Text()
}

func SigningKeyName(stage, appID string) string {
	return "ceap/" + stage + "/app/" + appID + "/signing-key"
}

func StackName(stage, appID string) string {
	return "ceap-" + stage + "-app-" + appID
}

type StackAPI interface {
	CreateStack(ctx context.Context, in *cloudformation.CreateStackInput, opts ...func(*cloudformation.Options)) (*cloudformation.CreateStackOutput, error)
	DeleteStack(ctx context.Context, in *cloudformation.DeleteStackInput, opts ...func(*cloudformation.Options)) (*cloudformation.DeleteStackOutput, error)
	DescribeStacks(ctx context.Context, in *cloudformation.DescribeStacksInput, opts ...func(*cloudformation.Options)) (*cloudformation.DescribeStacksOutput, error)
}

type SecretAPI interface {
	CreateSecret(ctx context.Context, in *secretsmanager.CreateSecretInput, opts ...func(*secretsmanager.Options)) (*secretsmanager.CreateSecretOutput, error)
	RestoreSecret(ctx context.Context, in *secretsmanager.RestoreSecretInput, opts ...func(*secretsmanager.Options)) (*secretsmanager.RestoreSecretOutput, error)
	PutSecretValue(ctx context.Context, in *secretsmanager.PutSecretValueInput, opts ...func(*secretsmanager.Options)) (*secretsmanager.PutSecretValueOutput, error)
	DeleteSecret(ctx context.Context, in *secretsmanager.DeleteSecretInput, opts ...func(*secretsmanager.Options)) (*secretsmanager.DeleteSecretOutput, error)
}

type StackRequest struct {
	Name        string
	TemplateURL string
	RoleARN     string
	Parameters  map[string]string
}

type Deployer struct {
	Stacks  StackAPI
	Secrets SecretAPI
}

func (d Deployer) CreateAppStack(ctx context.Context, req StackRequest) error {
	params := make([]cfntypes.Parameter, 0, len(req.Parameters))
	for k, v := range req.Parameters {
		params = append(params, cfntypes.Parameter{ParameterKey: aws.String(k), ParameterValue: aws.String(v)})
	}
	_, err := d.Stacks.CreateStack(ctx, &cloudformation.CreateStackInput{
		StackName: aws.String(req.Name), TemplateURL: aws.String(req.TemplateURL), RoleARN: aws.String(req.RoleARN),
		Parameters: params, Capabilities: []cfntypes.Capability{cfntypes.CapabilityCapabilityNamedIam},
		OnFailure: cfntypes.OnFailureDelete,
	})
	if err != nil {
		return fmt.Errorf("create stack %s: %w: %w", req.Name, ErrInstallFailed, err)
	}
	return nil
}

func (d Deployer) DeleteAppStack(ctx context.Context, name string) error {
	if _, err := d.Stacks.DeleteStack(ctx, &cloudformation.DeleteStackInput{StackName: aws.String(name)}); err != nil {
		return fmt.Errorf("delete stack %s: %w", name, err)
	}
	return nil
}

func (d Deployer) WriteAppSecret(ctx context.Context, name string, value []byte) error {
	_, err := d.Secrets.CreateSecret(ctx, &secretsmanager.CreateSecretInput{Name: aws.String(name), SecretString: aws.String(string(value))})
	var invalid *smtypes.InvalidRequestException
	var exists *smtypes.ResourceExistsException
	switch {
	case err == nil:
		return nil
	case errors.As(err, &invalid) && strings.Contains(invalid.ErrorMessage(), scheduledForDelete):
		if _, err := d.Secrets.RestoreSecret(ctx, &secretsmanager.RestoreSecretInput{SecretId: aws.String(name)}); err != nil {
			return fmt.Errorf("restore secret %s: %w", name, err)
		}
	case !errors.As(err, &exists):
		return fmt.Errorf("create secret %s: %w", name, err)
	}
	if _, err := d.Secrets.PutSecretValue(ctx, &secretsmanager.PutSecretValueInput{SecretId: aws.String(name), SecretString: aws.String(string(value))}); err != nil {
		return fmt.Errorf("write secret %s: %w", name, err)
	}
	return nil
}

func (d Deployer) DeleteAppSecret(ctx context.Context, name string) error {
	_, err := d.Secrets.DeleteSecret(ctx, &secretsmanager.DeleteSecretInput{SecretId: aws.String(name), RecoveryWindowInDays: aws.Int64(SecretRecoveryDays)})
	var missing *smtypes.ResourceNotFoundException
	if err != nil && !errors.As(err, &missing) {
		return fmt.Errorf("delete secret %s: %w", name, err)
	}
	return nil
}

func (d Deployer) ReadStackStatus(ctx context.Context, name string) (status, reason string, err error) {
	out, err := d.Stacks.DescribeStacks(ctx, &cloudformation.DescribeStacksInput{StackName: aws.String(name)})
	if err != nil && strings.Contains(err.Error(), "does not exist") {
		return StackGone, "", nil
	}
	if err != nil {
		return "", "", fmt.Errorf("describe stack %s: %w", name, err)
	}
	if len(out.Stacks) == 0 {
		return StackGone, "", nil
	}
	return string(out.Stacks[0].StackStatus), aws.ToString(out.Stacks[0].StackStatusReason), nil
}

func (d Deployer) PurgeAppSecret(ctx context.Context, name string) error {
	_, err := d.Secrets.DeleteSecret(ctx, &secretsmanager.DeleteSecretInput{SecretId: aws.String(name), ForceDeleteWithoutRecovery: aws.Bool(true)})
	var missing *smtypes.ResourceNotFoundException
	if err != nil && !errors.As(err, &missing) {
		return fmt.Errorf("purge secret %s: %w", name, err)
	}
	return nil
}
