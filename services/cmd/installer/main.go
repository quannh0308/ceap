package main

import (
	"context"
	"log"
	"os"
	"time"

	"github.com/aws/aws-lambda-go/lambda"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"

	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/app/install"
	"github.com/quannh0308/ceap/services/internal/platform/obs"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

func readSettings(getenv func(string) string) install.Settings {
	return install.Settings{
		Stage: getenv("CEAP_STAGE"), ArtifactsBucket: getenv("CEAP_ARTIFACTS_BUCKET"), Region: getenv("AWS_REGION"),
		CodePrefix: getenv("CEAP_APP_CODE_PREFIX"), DeployerRole: getenv("CEAP_APP_DEPLOYER_ROLE"),
	}
}

func main() {
	obs.Install(os.Stdout)
	awsCfg, err := awsconfig.LoadDefaultConfig(context.Background())
	if err != nil {
		log.Fatalf("start installer: %v", err)
	}
	settings := readSettings(os.Getenv)
	saga := install.Saga{
		Records:  store.NewApps(dynamodb.NewFromConfig(awsCfg), os.Getenv("CEAP_TABLE_NAME"), settings.Stage),
		Deployer: app.Deployer{Stacks: cloudformation.NewFromConfig(awsCfg), Secrets: secretsmanager.NewFromConfig(awsCfg)},
		Settings: settings, NewKey: app.NewSigningKey, Now: time.Now,
	}
	lambda.Start(saga.RunStep)
}
