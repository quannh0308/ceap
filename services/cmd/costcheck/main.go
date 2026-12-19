// Command costcheck is the monthly check of CEAP's cost ledger against Cost Explorer: on the 2nd of each month it
// compares last month's ledger total for the stage with the bill of the resources tagged ceap:stage.
package main

import (
	"context"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/aws/aws-lambda-go/lambda"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"

	"github.com/quannh0308/ceap/services/internal/platform/obs"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

const callTimeout = 30 * time.Second

func readEnv(getenv func(string) string) (stage, table string, err error) {
	stage, table = getenv("CEAP_STAGE"), getenv("CEAP_TABLE_NAME")
	if stage == "" || table == "" {
		return "", "", fmt.Errorf("CEAP_STAGE and CEAP_TABLE_NAME are required")
	}
	return stage, table, nil
}

func main() {
	obs.Install(os.Stdout)
	stage, table, err := readEnv(os.Getenv)
	if err != nil {
		log.Fatalf("start costcheck: %v", err)
	}
	awsCfg, err := awsconfig.LoadDefaultConfig(context.Background())
	if err != nil {
		log.Fatalf("start costcheck: %v", err)
	}
	d := Deps{Stage: stage, Now: time.Now, Book: store.NewCostLedger(dynamodb.NewFromConfig(awsCfg), table),
		Explorer: CostExplorer{HTTP: &http.Client{Timeout: callTimeout}, Credentials: awsCfg.Credentials, Now: time.Now}}
	lambda.Start(func(ctx context.Context) error {
		c, err := Check(ctx, d)
		if err != nil {
			return err
		}
		slog.InfoContext(ctx, "cost check", "month", c.Month, "state", c.State, "ledgerUsd", c.LedgerUSD, "billUsd", c.BillUSD, "words", c.Words)
		return nil
	})
}
