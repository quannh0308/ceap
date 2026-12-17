package main

import (
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"

	"github.com/quannh0308/ceap/services/internal/ingest/logrun"
)

func TestBuildStageReadsOpenBucketsAndAccounts(t *testing.T) {
	env := map[string]string{"CEAP_OPEN_BUCKETS": `[{"bucket":"noaa-ghcn-pds","region":"us-east-1"}]`, "CEAP_SOURCE_ACCOUNTS": "111122223333, ,444455556666",
		"CEAP_COPIER_ROLE_ARN": "arn:role", "AWS_REGION": "us-east-1"}
	st := buildStage(readImportEnv(func(k string) string { return env[k] }))
	if len(st.OpenBuckets) != 1 || st.OpenBuckets[0].Region != "us-east-1" || len(st.SourceAccounts) != 2 || st.CopierRole != "arn:role" || st.Region != "us-east-1" {
		t.Fatalf("stage %+v", st)
	}
	if d := buildImportDeps(aws.Config{}, importEnv{}, nil, nil, nil, logrun.Store{}); d.Store != nil {
		t.Fatal("no machine means no import routes")
	}
	if d := buildImportDeps(aws.Config{}, importEnv{machine: "m", copier: "c"}, nil, nil, nil, logrun.Store{}); d.Checker == nil || d.Workflow == nil {
		t.Fatalf("deps %+v", d)
	}
}
