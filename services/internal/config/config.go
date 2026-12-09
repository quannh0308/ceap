package config

import (
	"errors"
	"fmt"
	"regexp"
)

const StageRule = "^[a-z][a-z0-9]{1,7}$"

var stagePattern = regexp.MustCompile(StageRule)

var ErrInvalidStage = errors.New("invalid stage")

type Config struct {
	Stage         string
	TableName     string
	BusName       string
	Version       string
	LandingBucket string
	Workgroup     string
	TableCatalog  string
}

func ValidateStage(name string) error {
	if !stagePattern.MatchString(name) {
		return fmt.Errorf("%w %q: must match %s", ErrInvalidStage, name, StageRule)
	}
	return nil
}

func LoadConfig(getenv func(string) string) (Config, error) {
	values := map[string]string{}
	for _, key := range []string{
		"CEAP_STAGE", "CEAP_TABLE_NAME", "CEAP_BUS_NAME", "CEAP_VERSION",
		"CEAP_LANDING_BUCKET", "CEAP_ATHENA_WORKGROUP", "CEAP_TABLE_CATALOG",
	} {
		value := getenv(key)
		if value == "" {
			return Config{}, fmt.Errorf("load config: %s is empty", key)
		}
		values[key] = value
	}
	if err := ValidateStage(values["CEAP_STAGE"]); err != nil {
		return Config{}, fmt.Errorf("load config: %w", err)
	}
	return Config{
		Stage:     values["CEAP_STAGE"],
		TableName: values["CEAP_TABLE_NAME"],
		BusName:   values["CEAP_BUS_NAME"],
		Version:   values["CEAP_VERSION"],

		LandingBucket: values["CEAP_LANDING_BUCKET"],
		Workgroup:     values["CEAP_ATHENA_WORKGROUP"],
		TableCatalog:  values["CEAP_TABLE_CATALOG"],
	}, nil
}
