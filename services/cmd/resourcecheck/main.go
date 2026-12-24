package main

import (
	"context"
	"errors"

	"github.com/aws/aws-lambda-go/lambda"
)

func handle(context.Context) error {
	return errors.New("the daily resource check is not built yet in milestone 51")
}

func main() { lambda.Start(handle) }
