package config

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestValidateStage(t *testing.T) {
	tests := []struct {
		name  string
		stage string
		valid bool
	}{
		{"short", "dev", true},
		{"two chars", "d1", true},
		{"eight chars", "abcdefg1", true},
		{"one char", "d", false},
		{"nine chars", "abcdefgh1", false},
		{"upper case", "Dev", false},
		{"leading digit", "1dev", false},
		{"dash", "de-v", false},
		{"empty", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateStage(tt.stage)
			if (err == nil) != tt.valid {
				t.Fatalf("ValidateStage(%q) = %v, want valid=%v", tt.stage, err, tt.valid)
			}
			if err != nil && !errors.Is(err, ErrInvalidStage) {
				t.Fatalf("error %v is not ErrInvalidStage", err)
			}
		})
	}
}

func makeGetenv(values map[string]string) func(string) string {
	return func(key string) string { return values[key] }
}

func makeFullEnv() map[string]string {
	return map[string]string{
		"CEAP_STAGE":      "dev",
		"CEAP_TABLE_NAME": "ceap-dev-state",
		"CEAP_BUS_NAME":   "ceap-dev",
		"CEAP_VERSION":    "3f2c1ab",

		"CEAP_LANDING_BUCKET":   "ceap-dev-landing-123456789012",
		"CEAP_ATHENA_WORKGROUP": "ceap-dev",
		"CEAP_TABLE_CATALOG":    "s3tablescatalog/ceap-dev-tables",
		"CEAP_BEDROCK_MODEL_ID": "anthropic.claude-3-haiku-20240307-v1:0",

		"CEAP_RUN_STATE_MACHINE": "arn:aws:states:eu-west-1:123456789012:stateMachine:ceap-dev-run",
		"CEAP_USER_POOL_ID":      "eu-west-1_example",
		"CEAP_KEY_ID":            "arn:aws:kms:eu-west-1:123456789012:key/example",
		"CEAP_ANSWER_KEY_SECRET": "ceap/dev/answer-token-key",
		"CEAP_RESULTS_STREAM":    "ceap-dev-results",
	}
}

func TestLoadConfigReadsEveryVariable(t *testing.T) {
	got, err := LoadConfig(makeGetenv(makeFullEnv()))
	if err != nil {
		t.Fatal(err)
	}
	want := Config{
		Stage: "dev", TableName: "ceap-dev-state", BusName: "ceap-dev", Version: "3f2c1ab",
		LandingBucket: "ceap-dev-landing-123456789012", Workgroup: "ceap-dev",
		TableCatalog: "s3tablescatalog/ceap-dev-tables", BedrockModelID: "anthropic.claude-3-haiku-20240307-v1:0",
		RunMachine: "arn:aws:states:eu-west-1:123456789012:stateMachine:ceap-dev-run",
		UserPoolID: "eu-west-1_example", KeyID: "arn:aws:kms:eu-west-1:123456789012:key/example",
		AnswerKeySecret: "ceap/dev/answer-token-key", ResultsStream: "ceap-dev-results",
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("config mismatch (-want +got):\n%s", diff)
	}
	env := makeFullEnv()
	env["CEAP_TEST_WEBHOOK_STATUS"] = "500"
	if got, _ := LoadConfig(makeGetenv(env)); got.TestWebhookStatus != 500 {
		t.Fatalf("game day status = %d", got.TestWebhookStatus)
	}
	env["CEAP_UPLOAD_MAX_BYTES"] = "2199023255552"
	if got, _ := LoadConfig(makeGetenv(env)); got.UploadMaxBytes != 2<<40 {
		t.Fatalf("upload cap = %d", got.UploadMaxBytes)
	}
}

func TestLoadConfigNamesTheMissingVariable(t *testing.T) {
	for key := range makeFullEnv() {
		t.Run(key, func(t *testing.T) {
			env := makeFullEnv()
			env[key] = ""
			_, err := LoadConfig(makeGetenv(env))
			if err == nil || !strings.Contains(err.Error(), key) {
				t.Fatalf("LoadConfig error = %v, want it to name %s", err, key)
			}
		})
	}
}

func TestLoadConfigRejectsBadStage(t *testing.T) {
	env := makeFullEnv()
	env["CEAP_STAGE"] = "Prod-1"
	_, err := LoadConfig(makeGetenv(env))
	if !errors.Is(err, ErrInvalidStage) {
		t.Fatalf("LoadConfig error = %v, want ErrInvalidStage", err)
	}
}

func TestLoadProposerConfig(t *testing.T) {
	env := map[string]string{
		"CEAP_STAGE": "dev", "CEAP_TABLE_NAME": "ceap-dev-state", "CEAP_ATHENA_WORKGROUP": "ceap-dev",
		"CEAP_TABLE_CATALOG": "s3tablescatalog/ceap-dev-tables", "CEAP_BEDROCK_MODEL_ID": "anthropic.claude-3-haiku-20240307-v1:0",
	}
	got, err := LoadProposerConfig(makeGetenv(env))
	if err != nil {
		t.Fatal(err)
	}
	want := Config{
		Stage: "dev", TableName: "ceap-dev-state", Workgroup: "ceap-dev",
		TableCatalog: "s3tablescatalog/ceap-dev-tables", BedrockModelID: "anthropic.claude-3-haiku-20240307-v1:0",
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("config (-want +got):\n%s", diff)
	}
	delete(env, "CEAP_BEDROCK_MODEL_ID")
	if _, err := LoadProposerConfig(makeGetenv(env)); err == nil || !strings.Contains(err.Error(), "CEAP_BEDROCK_MODEL_ID") {
		t.Fatalf("err = %v", err)
	}
	env["CEAP_BEDROCK_MODEL_ID"], env["CEAP_STAGE"] = "m", "Bad"
	if _, err := LoadProposerConfig(makeGetenv(env)); !errors.Is(err, ErrInvalidStage) {
		t.Fatalf("err = %v", err)
	}
}

func TestLoadArbiterConfig(t *testing.T) {
	env := makeFullEnv()
	env["CEAP_ACTIONS_STREAM"] = "ceap-dev-actions"
	env["CEAP_ARTIFACTS_BUCKET"] = "ceap-dev-artifacts"
	got, err := LoadArbiterConfig(makeGetenv(env))
	if err != nil {
		t.Fatal(err)
	}
	want := Config{
		Stage: "dev", TableName: "ceap-dev-state", BusName: "ceap-dev", Workgroup: "ceap-dev",
		TableCatalog: "s3tablescatalog/ceap-dev-tables", ActionsStream: "ceap-dev-actions", ArtifactsBucket: "ceap-dev-artifacts",
		AnswerKeySecret: "ceap/dev/answer-token-key", BatchSize: DefaultBatchSize, ChannelShare: DefaultChannelShare,
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("config (-want +got):\n%s", diff)
	}
	env["CEAP_BATCH_SIZE"], env["CEAP_CHANNEL_SHARE"] = "250", "0.3"
	if got, _ := LoadArbiterConfig(makeGetenv(env)); got.BatchSize != 250 || got.ChannelShare != 0.3 {
		t.Fatalf("set config %+v", got)
	}
	env["CEAP_BATCH_SIZE"], env["CEAP_CHANNEL_SHARE"] = "0", "1.5"
	if got, _ := LoadArbiterConfig(makeGetenv(env)); got.BatchSize != DefaultBatchSize || got.ChannelShare != DefaultChannelShare {
		t.Fatalf("bad values must fall back: %+v", got)
	}
	delete(env, "CEAP_ACTIONS_STREAM")
	if _, err := LoadArbiterConfig(makeGetenv(env)); err == nil || !strings.Contains(err.Error(), "CEAP_ACTIONS_STREAM") {
		t.Fatalf("err = %v", err)
	}
}

func TestLoadExecutorConfig(t *testing.T) {
	env := makeFullEnv()
	env["CEAP_ACTIONS_STREAM"], env["CEAP_RESULTS_STREAM"], env["CEAP_ARTIFACTS_BUCKET"] = "ceap-dev-actions", "ceap-dev-results", "ceap-dev-artifacts"
	env["CEAP_API_URL"], env["CEAP_ASKS_CONFIG_SET"] = "https://api.example", "ceap-dev-asks"
	got, err := LoadExecutorConfig(makeGetenv(env))
	if err != nil {
		t.Fatal(err)
	}
	want := Config{
		Stage: "dev", TableName: "ceap-dev-state", BusName: "ceap-dev", ArtifactsBucket: "ceap-dev-artifacts",
		ActionsStream: "ceap-dev-actions", ResultsStream: "ceap-dev-results", AnswerKeySecret: "ceap/dev/answer-token-key",
		APIURL: "https://api.example", ConfigSet: "ceap-dev-asks", Workgroup: "ceap-dev", TableCatalog: "s3tablescatalog/ceap-dev-tables",
		KeyID: "arn:aws:kms:eu-west-1:123456789012:key/example",
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("config (-want +got):\n%s", diff)
	}
	delete(env, "CEAP_RESULTS_STREAM")
	if _, err := LoadExecutorConfig(makeGetenv(env)); err == nil || !strings.Contains(err.Error(), "CEAP_RESULTS_STREAM") {
		t.Fatalf("err = %v", err)
	}
}

func TestLoadScorerConfig(t *testing.T) {
	env := makeFullEnv()
	env["CEAP_ARTIFACTS_BUCKET"] = "ceap-dev-artifacts"
	env["CEAP_HOLD_GROUP"], env["CEAP_EXECUTOR_ARN"], env["CEAP_SCHEDULER_ROLE_ARN"] = "ceap-dev-holds", "arn:fn", "arn:role"
	got, err := LoadScorerConfig(makeGetenv(env))
	want := Config{
		Stage: "dev", TableName: "ceap-dev-state", BusName: "ceap-dev", ArtifactsBucket: "ceap-dev-artifacts",
		HoldGroup: "ceap-dev-holds", ExecutorARN: "arn:fn", SchedulerRole: "arn:role",
	}
	if diff := cmp.Diff(want, got); err != nil || diff != "" {
		t.Fatalf("err %v, config (-want +got):\n%s", err, diff)
	}
	delete(env, "CEAP_ARTIFACTS_BUCKET")
	if _, err := LoadScorerConfig(makeGetenv(env)); err == nil {
		t.Fatal("want an error")
	}
}
