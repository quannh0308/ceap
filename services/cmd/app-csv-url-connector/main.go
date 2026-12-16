package main

import (
	"context"
	"log"
	"net/http"
	"os"

	"github.com/aws/aws-lambda-go/lambda"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"

	"github.com/quannh0308/ceap/services/internal/act/executor/ask"
	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/appkit"
	"github.com/quannh0308/ceap/services/internal/platform/appkit/csvurl"
	"github.com/quannh0308/ceap/services/internal/platform/obs"
)

func main() {
	obs.Install(os.Stdout)
	awsCfg, err := awsconfig.LoadDefaultConfig(context.Background())
	if err != nil {
		log.Fatalf("start csv-url-connector: %v", err)
	}
	secrets := &ask.SecretStore{Client: secretsmanager.NewFromConfig(awsCfg)}
	deps := csvurl.Deps{Transport: http.DefaultTransport, Hosts: appkit.ParseHosts(os.Getenv("CEAP_ALLOWED_HOSTS")), TempDir: os.TempDir()}
	h := appkit.ConnectorHandler{Secrets: secrets, Stage: os.Getenv("CEAP_STAGE"), AppID: csvurl.AppID, Fetch: func(ctx context.Context, req app.ConnectorRequest) (app.ChannelReply, error) {
		return csvurl.PullCSV(ctx, deps, req)
	}}
	lambda.Start(h.HandleEvent)
}
