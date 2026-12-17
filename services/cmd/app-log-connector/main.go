package main

import (
	"context"
	"log"
	"os"

	"github.com/aws/aws-lambda-go/lambda"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"

	"github.com/quannh0308/ceap/services/internal/act/executor/ask"
	"github.com/quannh0308/ceap/services/internal/platform/appkit"
	"github.com/quannh0308/ceap/services/internal/platform/appkit/logconn"
	"github.com/quannh0308/ceap/services/internal/platform/obs"
)

func main() {
	obs.Install(os.Stdout)
	awsCfg, err := awsconfig.LoadDefaultConfig(context.Background())
	if err != nil {
		log.Fatalf("start log-connector: %v", err)
	}
	secrets := &ask.SecretStore{Client: secretsmanager.NewFromConfig(awsCfg)}
	h := appkit.ConnectorHandler{Secrets: secrets, Stage: os.Getenv("CEAP_STAGE"), AppID: logconn.AppID, Fetch: logconn.Pull, Handoff: true}
	lambda.Start(h.HandleEvent)
}
