package main

import (
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/sfn"

	"github.com/quannh0308/ceap/services/internal/ingest/logrun"
	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

// buildLogRunner hands logs connectors to the log run state machine, or nil when the stage has none.
func buildLogRunner(awsCfg aws.Config, db *dynamodb.Client, table, machine string, datasets *store.Datasets, catalog app.Catalog) app.LogStarter {
	if machine == "" {
		return nil
	}
	return logrun.Runner{
		Starter: logrun.Starter{Datasets: datasets, Sources: store.NewSources(db, table), Store: logrun.Store{Client: db, Table: table},
			Machine: logrun.StepFunctions{Client: sfn.NewFromConfig(awsCfg), Arn: machine}},
		Kinds: func(appID, name string) string {
			e, err := catalog.FindApp(appID)
			if err != nil {
				return ""
			}
			cn, _ := e.Manifest.FindConnector(name)
			return cn.Kind
		},
	}
}
