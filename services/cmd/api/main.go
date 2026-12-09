package main

import (
	"log"
	"os"

	"github.com/aws/aws-lambda-go/lambda"
	"github.com/awslabs/aws-lambda-go-api-proxy/httpadapter"

	"github.com/quannh0308/ceap/services/internal/api"
	"github.com/quannh0308/ceap/services/internal/config"
)

func main() {
	cfg, err := config.LoadConfig(os.Getenv)
	if err != nil {
		log.Fatalf("start api: %v", err)
	}
	lambda.Start(httpadapter.NewV2(api.NewHandler(cfg)).ProxyWithContext)
}
