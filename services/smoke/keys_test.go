//go:build smoke

package smoke

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"

	"github.com/quannh0308/ceap/services/internal/act/executor/ask"
	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/appkit"
	"github.com/quannh0308/ceap/services/internal/platform/appkit/slackask"
)

type smokeSecrets struct {
	real  appkit.SecretReader
	token string
}

func (s smokeSecrets) GetSecret(ctx context.Context, name string) ([]byte, error) {
	if strings.HasSuffix(name, "/"+slackask.AppID+"/"+slackask.TokenKey) {
		return []byte(s.token), nil
	}
	return s.real.GetSecret(ctx, name)
}

func TestSlackAskPostsOnceForOneKey(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	stage := requireEnv(t, "CEAP_SMOKE_STAGE")
	installed := installSmokeApp(ctx, t, newTokenClient(ctx, t), slackask.AppID)
	cfg, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	waitForAppStack(ctx, t, cloudformation.NewFromConfig(cfg), aws.ToString(installed.StackName))
	var posts atomic.Int32
	fake := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		posts.Add(1)
		time.Sleep(300 * time.Millisecond)
		_, _ = w.Write([]byte(`{"ok":true,"channel":"C1","ts":"1.0"}`))
	}))
	defer fake.Close()
	db := dynamodb.NewFromConfig(cfg)
	table := appkit.KeysTableName(stage, slackask.AppID)
	secrets := smokeSecrets{real: &ask.SecretStore{Client: secretsmanager.NewFromConfig(cfg)}, token: "fake-bot-token"}
	deps := slackask.Deps{HTTP: fake.Client(), Secrets: secrets, Stage: stage, APIURL: fake.URL}
	h := appkit.Handler{Secrets: secrets, Stage: stage, AppID: slackask.AppID, Keys: appkit.DynamoKeys{Client: db, Table: table}, Now: time.Now,
		Act: func(ctx context.Context, req app.ChannelRequest) (app.ChannelReply, error) {
			return slackask.PostAsk(ctx, deps, req)
		}}
	ev := signSmokeEvent(ctx, t, secrets, stage)
	replies := callConcurrently(ctx, t, h, ev, 3)
	again, err := h.HandleEvent(ctx, ev)
	if err != nil || again.Status != app.StatusSent || posts.Load() != 1 {
		t.Fatalf("replies %v again %+v posts %d err %v", replies, again, posts.Load(), err)
	}
	checkKeyItem(ctx, t, db, table)
}

func signSmokeEvent(ctx context.Context, t *testing.T, secrets appkit.SecretReader, stage string) app.LambdaEvent {
	t.Helper()
	actionID := "smoke-key-" + time.Now().UTC().Format("20060102T150405")
	req := app.ChannelRequest{Contract: app.Contract, ActionID: actionID, IdempotencyKey: app.IdempotencyKey(actionID, 1), Kind: "ask",
		Gap: map[string]any{"subject": "smoke", "field": "description"}, Config: map[string]string{"channel": "#smoke"}}
	body, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	key, err := secrets.GetSecret(ctx, app.SigningKeyName(stage, slackask.AppID))
	if err != nil {
		t.Fatal(err)
	}
	return app.LambdaEvent{Headers: map[string]string{app.SignatureHeader: app.SignBody(key, body), app.KeyHeader: req.IdempotencyKey}, Body: string(body)}
}

func callConcurrently(ctx context.Context, t *testing.T, h appkit.Handler, ev app.LambdaEvent, n int) []string {
	t.Helper()
	var mu sync.Mutex
	var wg sync.WaitGroup
	var statuses []string
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			reply, err := h.HandleEvent(ctx, ev)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				statuses = append(statuses, "error: "+err.Error())
				return
			}
			statuses = append(statuses, reply.Status)
		}()
	}
	wg.Wait()
	return statuses
}

func checkKeyItem(ctx context.Context, t *testing.T, db *dynamodb.Client, table string) {
	t.Helper()
	ttl, err := db.DescribeTimeToLive(ctx, &dynamodb.DescribeTimeToLiveInput{TableName: aws.String(table)})
	if err != nil || ttl.TimeToLiveDescription == nil || aws.ToString(ttl.TimeToLiveDescription.AttributeName) != "expiresAt" ||
		ttl.TimeToLiveDescription.TimeToLiveStatus != types.TimeToLiveStatusEnabled {
		t.Fatalf("ttl %+v err %v", ttl, err)
	}
}
