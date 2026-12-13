package app

import (
	"context"
	"errors"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	cfntypes "github.com/aws/aws-sdk-go-v2/service/cloudformation/types"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"
	smtypes "github.com/aws/aws-sdk-go-v2/service/secretsmanager/types"
)

type fakeStacks struct {
	created *cloudformation.CreateStackInput
	deleted string
	err     error
}

func (f *fakeStacks) CreateStack(_ context.Context, in *cloudformation.CreateStackInput, _ ...func(*cloudformation.Options)) (*cloudformation.CreateStackOutput, error) {
	f.created = in
	return &cloudformation.CreateStackOutput{}, f.err
}

func (f *fakeStacks) DeleteStack(_ context.Context, in *cloudformation.DeleteStackInput, _ ...func(*cloudformation.Options)) (*cloudformation.DeleteStackOutput, error) {
	f.deleted = aws.ToString(in.StackName)
	return &cloudformation.DeleteStackOutput{}, f.err
}

func (f *fakeStacks) DescribeStacks(_ context.Context, in *cloudformation.DescribeStacksInput, _ ...func(*cloudformation.Options)) (*cloudformation.DescribeStacksOutput, error) {
	if f.err != nil {
		return nil, f.err
	}
	if aws.ToString(in.StackName) == "gone" {
		return &cloudformation.DescribeStacksOutput{}, nil
	}
	return &cloudformation.DescribeStacksOutput{Stacks: []cfntypes.Stack{{StackStatus: cfntypes.StackStatusCreateFailed, StackStatusReason: aws.String("no role")}}}, nil
}

type fakeSecretAPI struct {
	createErr, deleteErr error
	calls                []string
	window               int64
	forced               bool
}

func (f *fakeSecretAPI) CreateSecret(context.Context, *secretsmanager.CreateSecretInput, ...func(*secretsmanager.Options)) (*secretsmanager.CreateSecretOutput, error) {
	f.calls = append(f.calls, "create")
	return &secretsmanager.CreateSecretOutput{}, f.createErr
}

func (f *fakeSecretAPI) RestoreSecret(context.Context, *secretsmanager.RestoreSecretInput, ...func(*secretsmanager.Options)) (*secretsmanager.RestoreSecretOutput, error) {
	f.calls = append(f.calls, "restore")
	return &secretsmanager.RestoreSecretOutput{}, nil
}

func (f *fakeSecretAPI) PutSecretValue(context.Context, *secretsmanager.PutSecretValueInput, ...func(*secretsmanager.Options)) (*secretsmanager.PutSecretValueOutput, error) {
	f.calls = append(f.calls, "put")
	return &secretsmanager.PutSecretValueOutput{}, nil
}

func (f *fakeSecretAPI) DeleteSecret(_ context.Context, in *secretsmanager.DeleteSecretInput, _ ...func(*secretsmanager.Options)) (*secretsmanager.DeleteSecretOutput, error) {
	f.window = aws.ToInt64(in.RecoveryWindowInDays)
	f.forced = aws.ToBool(in.ForceDeleteWithoutRecovery)
	return &secretsmanager.DeleteSecretOutput{}, f.deleteErr
}

func TestCreateAppStackPassesTheRoleAndParameters(t *testing.T) {
	st := &fakeStacks{}
	err := Deployer{Stacks: st}.CreateAppStack(context.Background(), StackRequest{Name: "s", TemplateURL: "https://t", RoleARN: "r", Parameters: map[string]string{"CodeKey": "k"}})
	if err != nil || aws.ToString(st.created.RoleARN) != "r" || st.created.OnFailure != cfntypes.OnFailureDelete || aws.ToString(st.created.Parameters[0].ParameterValue) != "k" {
		t.Fatalf("in %+v err %v", st.created, err)
	}
	st.err = errors.New("denied")
	if err := (Deployer{Stacks: st}).CreateAppStack(context.Background(), StackRequest{Name: "s"}); !errors.Is(err, ErrInstallFailed) {
		t.Fatalf("err %v", err)
	}
	if err := (Deployer{Stacks: st}).DeleteAppStack(context.Background(), "s"); err == nil || st.deleted != "s" {
		t.Fatalf("delete err %v", err)
	}
}

func TestWriteAppSecretCreatesRestoresOrOverwrites(t *testing.T) {
	cases := map[string]struct {
		err  error
		want []string
		ok   bool
	}{
		"new":       {nil, []string{"create"}, true},
		"exists":    {&smtypes.ResourceExistsException{}, []string{"create", "put"}, true},
		"scheduled": {&smtypes.InvalidRequestException{Message: aws.String("the secret is scheduled for deletion")}, []string{"create", "restore", "put"}, true},
		"denied":    {errors.New("denied"), []string{"create"}, false},
	}
	for name, c := range cases {
		sm := &fakeSecretAPI{createErr: c.err}
		err := Deployer{Secrets: sm}.WriteAppSecret(context.Background(), "ceap/dev/app/x/signing-key", []byte("k"))
		if (err == nil) != c.ok || len(sm.calls) != len(c.want) || sm.calls[len(sm.calls)-1] != c.want[len(c.want)-1] {
			t.Errorf("%s: calls %v err %v", name, sm.calls, err)
		}
	}
}

func TestDeleteAppSecretMarksItForDeletion(t *testing.T) {
	sm := &fakeSecretAPI{deleteErr: &smtypes.ResourceNotFoundException{}}
	if err := (Deployer{Secrets: sm}).DeleteAppSecret(context.Background(), "n"); err != nil || sm.window != SecretRecoveryDays {
		t.Fatalf("window %d err %v", sm.window, err)
	}
	sm.deleteErr = errors.New("denied")
	if err := (Deployer{Secrets: sm}).DeleteAppSecret(context.Background(), "n"); err == nil {
		t.Fatal("error lost")
	}
}

func TestNamesAndKeys(t *testing.T) {
	if StackName("dev", "slack-ask") != "ceap-dev-app-slack-ask" || SigningKeyName("dev", "x") != "ceap/dev/app/x/signing-key" {
		t.Fatal("names")
	}
	if a, b := NewSigningKey(), NewSigningKey(); len(a) < 40 || a == b {
		t.Fatalf("keys %s %s", a, b)
	}
}

func TestReadStackStatusAndPurgeSecret(t *testing.T) {
	st := &fakeStacks{}
	d := Deployer{Stacks: st, Secrets: &fakeSecretAPI{}}
	status, reason, err := d.ReadStackStatus(context.Background(), "s")
	if err != nil || status != "CREATE_FAILED" || reason != "no role" {
		t.Fatalf("%s %s %v", status, reason, err)
	}
	if status, _, _ := d.ReadStackStatus(context.Background(), "gone"); status != StackGone {
		t.Fatalf("empty: %s", status)
	}
	st.err = errors.New("Stack with id s does not exist")
	if status, _, err := d.ReadStackStatus(context.Background(), "s"); err != nil || status != StackGone {
		t.Fatalf("missing: %s %v", status, err)
	}
	st.err = errors.New("throttled")
	if _, _, err := d.ReadStackStatus(context.Background(), "s"); err == nil {
		t.Fatal("error lost")
	}
	sec := &fakeSecretAPI{}
	if err := (Deployer{Secrets: sec}).PurgeAppSecret(context.Background(), "k"); err != nil || !sec.forced {
		t.Fatalf("purge %v forced %v", err, sec.forced)
	}
	sec.deleteErr = errors.New("x")
	if err := (Deployer{Secrets: sec}).PurgeAppSecret(context.Background(), "k"); err == nil {
		t.Fatal("error lost")
	}
}
