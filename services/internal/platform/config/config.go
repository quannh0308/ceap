package config

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
)

const (
	StageRule           = "^[a-z][a-z0-9]{1,7}$"
	DefaultBatchSize    = 500
	DefaultChannelShare = 0.5
)

var stagePattern = regexp.MustCompile(StageRule)

var ErrInvalidStage = errors.New("invalid stage")

type Config struct {
	Stage           string
	TableName       string
	BusName         string
	Version         string
	LandingBucket   string
	Workgroup       string
	TableCatalog    string
	PersonalCatalog string
	// PersonalReadRole is assumed with a dataset tag to read that dataset's personal table; PersonalWorkgroup runs it.
	PersonalReadRole  string
	PersonalWorkgroup string
	ActionsStream     string
	RunMachine        string
	TrainMachine      string

	ArtifactsBucket string
	AuditBucket     string
	ResultsStream   string

	BedrockModelID string

	UserPoolID      string
	KeyID           string
	AnswerKeySecret string
	HoldGroup       string
	ExecutorARN     string
	SchedulerRole   string
	APIURL          string
	ConfigSet       string

	Region          string
	AppDeployerRole string
	AppCodePrefix   string
	InstallMachine  string
	ConnectorTarget string
	ConnectorRole   string
	ProgramRole     string
	APIFunction     string
	WorkQueueURL    string
	WorkerMode      string
	ChecksJob       string
	ChecksMachine   string
	AnomalyJob      string
	RollupJob       string
	CubeJob         string
	CubeSizing      string
	StatusJob       string
	BrainJob        string
	BrainLearn      string
	OutcomeScore    string
	SlotRun         string
	MonitorJob      string
	ForecastJob     string
	PushTestTopic   string

	BatchSize      int
	ChannelShare   float64
	UploadMaxBytes int64

	TestWebhookStatus int
}

func ValidateStage(name string) error {
	if !stagePattern.MatchString(name) {
		return fmt.Errorf("%w %q: must match %s", ErrInvalidStage, name, StageRule)
	}
	return nil
}

func readEnv(getenv func(string) string, keys ...string) (map[string]string, error) {
	values := map[string]string{}
	for _, key := range keys {
		value := getenv(key)
		if value == "" {
			return nil, fmt.Errorf("load config: %s is empty", key)
		}
		values[key] = value
	}
	if err := ValidateStage(values["CEAP_STAGE"]); err != nil {
		return nil, fmt.Errorf("load config: %w", err)
	}
	return values, nil
}

func LoadConfig(getenv func(string) string) (Config, error) {
	values, err := readEnv(getenv, "CEAP_STAGE", "CEAP_TABLE_NAME", "CEAP_BUS_NAME", "CEAP_VERSION",
		"CEAP_LANDING_BUCKET", "CEAP_ATHENA_WORKGROUP", "CEAP_TABLE_CATALOG", "CEAP_BEDROCK_MODEL_ID", "CEAP_RUN_STATE_MACHINE",
		"CEAP_USER_POOL_ID", "CEAP_KEY_ID", "CEAP_ANSWER_KEY_SECRET", "CEAP_RESULTS_STREAM")
	if err != nil {
		return Config{}, err
	}
	return Config{
		Stage:     values["CEAP_STAGE"],
		TableName: values["CEAP_TABLE_NAME"],
		BusName:   values["CEAP_BUS_NAME"],
		Version:   values["CEAP_VERSION"],

		LandingBucket: values["CEAP_LANDING_BUCKET"],
		Workgroup:     values["CEAP_ATHENA_WORKGROUP"],
		TableCatalog:  values["CEAP_TABLE_CATALOG"],
		RunMachine:    values["CEAP_RUN_STATE_MACHINE"],

		BedrockModelID:  values["CEAP_BEDROCK_MODEL_ID"],
		UserPoolID:      values["CEAP_USER_POOL_ID"],
		KeyID:           values["CEAP_KEY_ID"],
		AnswerKeySecret: values["CEAP_ANSWER_KEY_SECRET"],
		ResultsStream:   values["CEAP_RESULTS_STREAM"],
		ArtifactsBucket: getenv("CEAP_ARTIFACTS_BUCKET"), AuditBucket: getenv("CEAP_AUDIT_BUCKET"),
		TrainMachine:    getenv("CEAP_TRAIN_STATE_MACHINE"),
		Region:          getenv("AWS_REGION"),
		AppDeployerRole: getenv("CEAP_APP_DEPLOYER_ROLE"),
		AppCodePrefix:   getenv("CEAP_APP_CODE_PREFIX"),
		InstallMachine:  getenv("CEAP_INSTALL_MACHINE"),
		ConnectorTarget: getenv("CEAP_CONNECTOR_TARGET_ARN"),
		ConnectorRole:   getenv("CEAP_CONNECTOR_ROLE_ARN"),
		ProgramRole:     getenv("CEAP_PROGRAM_SCHEDULE_ROLE_ARN"),
		APIFunction:     getenv("CEAP_API_FUNCTION_ARN"),
		WorkQueueURL:    getenv("CEAP_WORK_QUEUE_URL"),
		ChecksJob:       getenv("CEAP_CHECKS_JOB"), ChecksMachine: getenv("CEAP_CHECKS_STATE_MACHINE"),
		AnomalyJob: getenv("CEAP_ANOMALY_JOB"),
		RollupJob:  getenv("CEAP_ROLLUP_JOB"), CubeJob: getenv("CEAP_CUBE_JOB"), CubeSizing: getenv("CEAP_CUBE_SIZING"),
		StatusJob: getenv("CEAP_STATUS_JOB"),
		BrainJob:  getenv("CEAP_BRAIN_JOB"), BrainLearn: getenv("CEAP_BRAINLEARN_STATE_MACHINE"), OutcomeScore: getenv("CEAP_OUTCOMESCORE_STATE_MACHINE"), SlotRun: getenv("CEAP_SLOTRUN_STATE_MACHINE"), MonitorJob: getenv("CEAP_MONITOR_JOB"), ForecastJob: getenv("CEAP_FORECAST_JOB"), PushTestTopic: getenv("CEAP_PUSH_TEST_TOPIC"),
		TestWebhookStatus: readPositiveInt(getenv("CEAP_TEST_WEBHOOK_STATUS"), 0), UploadMaxBytes: int64(readPositiveInt(getenv("CEAP_UPLOAD_MAX_BYTES"), 0)),
	}, nil
}

func LoadWorkerConfig(getenv func(string) string) (Config, error) {
	values, err := readEnv(getenv, "CEAP_STAGE", "CEAP_TABLE_NAME", "CEAP_LANDING_BUCKET")
	if err != nil {
		return Config{}, err
	}
	return Config{
		Stage: values["CEAP_STAGE"], TableName: values["CEAP_TABLE_NAME"], LandingBucket: values["CEAP_LANDING_BUCKET"],
		WorkerMode: getenv("CEAP_WORKER_MODE"), Workgroup: getenv("CEAP_ATHENA_WORKGROUP"), TableCatalog: getenv("CEAP_TABLE_CATALOG"),
	}, nil
}

func LoadProposerConfig(getenv func(string) string) (Config, error) {
	values, err := readEnv(getenv, "CEAP_STAGE", "CEAP_TABLE_NAME", "CEAP_ATHENA_WORKGROUP",
		"CEAP_TABLE_CATALOG", "CEAP_BEDROCK_MODEL_ID")
	if err != nil {
		return Config{}, err
	}
	return Config{
		Stage:          values["CEAP_STAGE"],
		TableName:      values["CEAP_TABLE_NAME"],
		Workgroup:      values["CEAP_ATHENA_WORKGROUP"],
		TableCatalog:   values["CEAP_TABLE_CATALOG"],
		BedrockModelID: values["CEAP_BEDROCK_MODEL_ID"],
	}, nil
}

func LoadArbiterConfig(getenv func(string) string) (Config, error) {
	values, err := readEnv(getenv, "CEAP_STAGE", "CEAP_TABLE_NAME", "CEAP_BUS_NAME", "CEAP_ATHENA_WORKGROUP",
		"CEAP_TABLE_CATALOG", "CEAP_ACTIONS_STREAM", "CEAP_ARTIFACTS_BUCKET", "CEAP_ANSWER_KEY_SECRET")
	if err != nil {
		return Config{}, err
	}
	return Config{
		Stage:           values["CEAP_STAGE"],
		TableName:       values["CEAP_TABLE_NAME"],
		BusName:         values["CEAP_BUS_NAME"],
		Workgroup:       values["CEAP_ATHENA_WORKGROUP"],
		TableCatalog:    values["CEAP_TABLE_CATALOG"],
		ActionsStream:   values["CEAP_ACTIONS_STREAM"],
		ArtifactsBucket: values["CEAP_ARTIFACTS_BUCKET"],
		AnswerKeySecret: values["CEAP_ANSWER_KEY_SECRET"],
		BatchSize:       readPositiveInt(getenv("CEAP_BATCH_SIZE"), DefaultBatchSize),
		ChannelShare:    readShare(getenv("CEAP_CHANNEL_SHARE"), DefaultChannelShare),
	}, nil
}

func readPositiveInt(raw string, fallback int) int {
	v, err := strconv.Atoi(raw)
	if err != nil || v < 1 {
		return fallback
	}
	return v
}

func readShare(raw string, fallback float64) float64 {
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil || v <= 0 || v > 1 {
		return fallback
	}
	return v
}

func LoadExecutorConfig(getenv func(string) string) (Config, error) {
	values, err := readEnv(getenv, "CEAP_STAGE", "CEAP_TABLE_NAME", "CEAP_BUS_NAME", "CEAP_ARTIFACTS_BUCKET",
		"CEAP_ACTIONS_STREAM", "CEAP_RESULTS_STREAM", "CEAP_ANSWER_KEY_SECRET", "CEAP_API_URL", "CEAP_ASKS_CONFIG_SET",
		"CEAP_ATHENA_WORKGROUP", "CEAP_TABLE_CATALOG")
	if err != nil {
		return Config{}, err
	}
	return Config{
		Stage:            values["CEAP_STAGE"],
		TableName:        values["CEAP_TABLE_NAME"],
		BusName:          values["CEAP_BUS_NAME"],
		ArtifactsBucket:  values["CEAP_ARTIFACTS_BUCKET"],
		ActionsStream:    values["CEAP_ACTIONS_STREAM"],
		ResultsStream:    values["CEAP_RESULTS_STREAM"],
		AnswerKeySecret:  values["CEAP_ANSWER_KEY_SECRET"],
		APIURL:           values["CEAP_API_URL"],
		ConfigSet:        values["CEAP_ASKS_CONFIG_SET"],
		Workgroup:        values["CEAP_ATHENA_WORKGROUP"],
		TableCatalog:     values["CEAP_TABLE_CATALOG"],
		PersonalCatalog:  getenv("CEAP_PERSONAL_CATALOG"),
		PersonalReadRole: getenv("CEAP_PERSONAL_READ_ROLE"), PersonalWorkgroup: getenv("CEAP_PERSONAL_WORKGROUP"),
		KeyID: getenv("CEAP_KEY_ID"),
	}, nil
}

func LoadScorerConfig(getenv func(string) string) (Config, error) {
	values, err := readEnv(getenv, "CEAP_STAGE", "CEAP_TABLE_NAME", "CEAP_BUS_NAME", "CEAP_ARTIFACTS_BUCKET",
		"CEAP_HOLD_GROUP", "CEAP_EXECUTOR_ARN", "CEAP_SCHEDULER_ROLE_ARN")
	if err != nil {
		return Config{}, err
	}
	return Config{
		Stage: values["CEAP_STAGE"], TableName: values["CEAP_TABLE_NAME"], BusName: values["CEAP_BUS_NAME"],
		ArtifactsBucket: values["CEAP_ARTIFACTS_BUCKET"], HoldGroup: values["CEAP_HOLD_GROUP"],
		ExecutorARN: values["CEAP_EXECUTOR_ARN"], SchedulerRole: values["CEAP_SCHEDULER_ROLE_ARN"],
	}, nil
}
