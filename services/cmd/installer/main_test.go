package main

import "testing"

func TestReadSettings(t *testing.T) {
	env := map[string]string{"CEAP_STAGE": "dev", "CEAP_ARTIFACTS_BUCKET": "b", "AWS_REGION": "us-east-1", "CEAP_APP_CODE_PREFIX": "apps/", "CEAP_APP_DEPLOYER_ROLE": "r"}
	got := readSettings(func(k string) string { return env[k] })
	if got.Stage != "dev" || got.ArtifactsBucket != "b" || got.Region != "us-east-1" || got.CodePrefix != "apps/" || got.DeployerRole != "r" {
		t.Fatalf("%+v", got)
	}
}
