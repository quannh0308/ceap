// Command devlogin is the dev stage's short sign-in: POST /dev/login with the short pair returns the admin user's tokens.
package main

import (
	"context"
	"log"
	"os"

	"github.com/aws/aws-lambda-go/lambda"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	cip "github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"

	"github.com/quannh0308/ceap/services/internal/platform/devlogin"
	"github.com/quannh0308/ceap/services/internal/platform/obs"
)

func newHandler(secrets devlogin.SecretReader, auth devlogin.Authenticator, getenv func(string) string) devlogin.Handler {
	return devlogin.Handler{
		Secrets:  secrets,
		Auth:     auth,
		SecretID: getenv("CEAP_LOGIN_SECRET"),
		PoolID:   getenv("CEAP_USER_POOL_ID"),
		Clients:  map[string]string{"web": getenv("CEAP_WEB_CLIENT_ID"), "cli": getenv("CEAP_CLI_CLIENT_ID")},
	}
}

func main() {
	obs.Install(os.Stdout)
	awsCfg, err := awsconfig.LoadDefaultConfig(context.Background())
	if err != nil {
		log.Fatalf("start devlogin: %v", err)
	}
	lambda.Start(newHandler(secretsmanager.NewFromConfig(awsCfg), cip.NewFromConfig(awsCfg), os.Getenv).Handle)
}
