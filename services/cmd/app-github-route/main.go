package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/aws/aws-lambda-go/lambda"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"

	"github.com/quannh0308/ceap/services/internal/act/executor/ask"
	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/appkit"
	"github.com/quannh0308/ceap/services/internal/platform/appkit/githubroute"
	"github.com/quannh0308/ceap/services/internal/platform/obs"
)

func main() {
	obs.Install(os.Stdout)
	awsCfg, err := awsconfig.LoadDefaultConfig(context.Background())
	if err != nil {
		log.Fatalf("start github-route: %v", err)
	}
	secrets := &ask.SecretStore{Client: secretsmanager.NewFromConfig(awsCfg)}
	client := &http.Client{Timeout: 20 * time.Second, Transport: appkit.AllowHosts(http.DefaultTransport, appkit.ParseHosts(os.Getenv("CEAP_ALLOWED_HOSTS")))}
	deps := githubroute.Deps{HTTP: client, Secrets: secrets, Stage: os.Getenv("CEAP_STAGE"), APIURL: githubroute.DefaultAPIURL}
	keys := appkit.DynamoKeys{Client: dynamodb.NewFromConfig(awsCfg), Table: appkit.KeysTableName(deps.Stage, githubroute.AppID)}
	h := appkit.Handler{Secrets: secrets, Stage: deps.Stage, AppID: githubroute.AppID, Keys: keys, Now: time.Now, Act: func(ctx context.Context, req app.ChannelRequest) (app.ChannelReply, error) {
		return githubroute.RouteGap(ctx, deps, req)
	}}
	lambda.Start(h.HandleEvent)
}
