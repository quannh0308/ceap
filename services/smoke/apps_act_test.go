//go:build smoke

package smoke

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"

	"github.com/quannh0308/ceap/services/internal/act/executor/ask"
	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/client/gen"
)

func TestSlackAskSendsOneAsk(t *testing.T) {
	channel := requireEnv(t, "CEAP_SMOKE_SLACK_CHANNEL")
	req := app.ChannelRequest{ActionID: "smoke-" + time.Now().UTC().Format("20060102T150405"), Kind: "ask",
		Gap: map[string]any{"subject": "smoke", "field": "description"}, Config: map[string]string{"channel": channel}}
	callInstalledApp(t, "slack-ask", req, 1)
}

func TestGitHubRouteOpensOneIssue(t *testing.T) {
	repo := requireEnv(t, "CEAP_SMOKE_GITHUB_REPO")
	req := app.ChannelRequest{ActionID: "smoke-" + time.Now().UTC().Format("20060102T150405"), Kind: "route",
		Gap: map[string]any{"programId": "data-fix", "subject": "smoke"}, Config: map[string]string{"repo": repo}}
	callInstalledApp(t, "github-route", req, 2)
}

func callInstalledApp(t *testing.T, id string, req app.ChannelRequest, times int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	stage := requireEnv(t, "CEAP_SMOKE_STAGE")
	installed := installSmokeApp(ctx, t, newTokenClient(ctx, t), id)
	cfg, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	waitForAppStack(ctx, t, cloudformation.NewFromConfig(cfg), aws.ToString(installed.StackName))
	key, err := (&ask.SecretStore{Client: secretsmanager.NewFromConfig(cfg)}).GetSecret(ctx, app.SigningKeyName(stage, id))
	if err != nil {
		t.Fatal(err)
	}
	d := app.Dispatcher{
		Invoker: app.Caller{Lambda: lambda.NewFromConfig(cfg)}, Target: app.Target{Runtime: app.TargetLambda, Name: app.StackName(stage, id)},
		Key: key, Sleep: func(context.Context, time.Duration) error { return nil },
	}
	for range times {
		reply, err := app.DispatchAction(ctx, d, req)
		if err != nil || reply.Status != app.StatusSent {
			t.Fatalf("reply %+v %s err %v", reply, reply.Result, err)
		}
	}
}

func installSmokeApp(ctx context.Context, t *testing.T, c *gen.ClientWithResponses, id string) gen.AppInstall {
	t.Helper()
	got, err := c.GetAppWithResponse(ctx, id)
	if err != nil || got.JSON200 == nil {
		t.Fatalf("get app %s: %v", id, err)
	}
	if got.JSON200.Installed != nil {
		return waitForInstall(ctx, t, c, id)
	}
	resp, err := c.InstallAppWithResponse(ctx, id)
	if err != nil || (resp.JSON200 == nil && resp.JSON202 == nil) {
		t.Fatalf("install %s: %v %s", id, err, resp.Body)
	}
	t.Cleanup(func() {
		out, err := c.UninstallAppWithResponse(context.Background(), id)
		if err != nil || out.StatusCode() != http.StatusNoContent {
			t.Errorf("uninstall %s: %v", id, err)
		}
	})
	if resp.JSON200 != nil {
		return *resp.JSON200
	}
	return waitForInstall(ctx, t, c, id)
}

func waitForInstall(ctx context.Context, t *testing.T, c *gen.ClientWithResponses, id string) gen.AppInstall {
	t.Helper()
	for ctx.Err() == nil {
		got, err := c.GetAppWithResponse(ctx, id)
		if err != nil || got.JSON200 == nil {
			t.Fatalf("read install of %s: %v", id, err)
		}
		if got.JSON200.Installed == nil {
			time.Sleep(10 * time.Second)
			continue
		}
		in := *got.JSON200.Installed
		if in.Status == nil || *in.Status == gen.AppInstallStatusInstalled {
			return in
		}
		if *in.Status != gen.AppInstallStatusInstalling {
			t.Fatalf("install of %s ended %s: %s", id, *in.Status, aws.ToString(in.Reason))
		}
		time.Sleep(10 * time.Second)
	}
	t.Fatalf("install of %s did not end", id)
	return gen.AppInstall{}
}

func waitForAppStack(ctx context.Context, t *testing.T, cfn *cloudformation.Client, name string) {
	t.Helper()
	for ctx.Err() == nil {
		out, err := cfn.DescribeStacks(ctx, &cloudformation.DescribeStacksInput{StackName: aws.String(name)})
		if err == nil && len(out.Stacks) == 1 && out.Stacks[0].StackStatus == "CREATE_COMPLETE" {
			return
		}
		time.Sleep(10 * time.Second)
	}
	t.Fatalf("stack %s is not ready", name)
}
