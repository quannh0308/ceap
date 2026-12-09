package main

import (
	"log"
	"net/http"
	"os"

	"github.com/aws/aws-lambda-go/lambda"
	"github.com/awslabs/aws-lambda-go-api-proxy/httpadapter"

	"github.com/quannh0308/ceap/services/internal/config"
)

func main() {
	if _, err := config.LoadConfig(os.Getenv); err != nil {
		log.Fatalf("start api: %v", err)
	}
	lambda.Start(httpadapter.NewV2(http.NotFoundHandler()).ProxyWithContext)
}
