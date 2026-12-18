package main

import (
	"encoding/json"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	lambdasvc "github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/sfn"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/ingest/logrun"
	"github.com/quannh0308/ceap/services/internal/ingest/source"
	"github.com/quannh0308/ceap/services/internal/platform/api"
	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

type importEnv struct {
	machine, copier, copierRole, openBuckets, accounts, region, logrun string
}

func readImportEnv(getenv func(string) string) importEnv {
	return importEnv{machine: getenv("CEAP_IMPORT_STATE_MACHINE"), copier: getenv("CEAP_COPIER_FUNCTION"), copierRole: getenv("CEAP_COPIER_ROLE_ARN"),
		openBuckets: getenv("CEAP_OPEN_BUCKETS"), accounts: getenv("CEAP_SOURCE_ACCOUNTS"), region: getenv("AWS_REGION"), logrun: getenv("CEAP_LOGRUN_STATE_MACHINE")}
}

func buildStage(e importEnv) source.Stage {
	st := source.Stage{Region: e.region, CopierRole: e.copierRole}
	_ = json.Unmarshal([]byte(e.openBuckets), &st.OpenBuckets)
	for _, a := range strings.Split(e.accounts, ",") {
		if a = strings.TrimSpace(a); a != "" {
			st.SourceAccounts = append(st.SourceAccounts, a)
		}
	}
	return st
}

func buildImportDeps(awsCfg aws.Config, e importEnv, sources *store.Sources, datasets dataset.Repository, owners org.OwnerReader, ledger logrun.Store) api.ImportDeps {
	if e.machine == "" || e.copier == "" {
		return api.ImportDeps{}
	}
	var logs api.LogRunStarter
	if e.logrun != "" {
		logs = logrun.Starter{Datasets: datasets, Sources: sources, Store: ledger, Machine: logrun.StepFunctions{Client: sfn.NewFromConfig(awsCfg), Arn: e.logrun}}
	}
	claims, _ := owners.(api.OwnerWriter)
	return api.ImportDeps{Owners: owners, Claims: claims, Logs: logs, Deps: source.Deps{
		Store: sources, Datasets: datasets, Stage: buildStage(e),
		Checker:  source.LambdaChecker{Client: lambdasvc.NewFromConfig(awsCfg), Function: e.copier},
		Workflow: source.Machine{Client: sfn.NewFromConfig(awsCfg), Arn: e.machine},
	}}
}
