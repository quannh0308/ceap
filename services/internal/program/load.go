package program

import (
	"fmt"
	"os"
	"path/filepath"

	"go.yaml.in/yaml/v4"
)

const SpecFile = "program.yaml"

func LoadDir(dir string) (specYAML, gapsSQL []byte, err error) {
	specYAML, err = os.ReadFile(filepath.Join(dir, SpecFile))
	if err != nil {
		return nil, nil, fmt.Errorf("load program %s: %w", dir, err)
	}
	var head struct {
		Gaps string `yaml:"gaps"`
	}
	if yaml.Unmarshal(specYAML, &head) != nil || !gapsFilePattern.MatchString(head.Gaps) {
		return specYAML, nil, nil
	}
	gapsSQL, err = os.ReadFile(filepath.Join(dir, head.Gaps))
	if err != nil {
		return nil, nil, fmt.Errorf("load program %s: %w", dir, err)
	}
	return specYAML, gapsSQL, nil
}
