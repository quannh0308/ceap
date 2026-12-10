package program

import (
	"errors"
	"fmt"
	"strings"
)

var ErrJobNotAllowed = errors.New("job not allowed")

type JobNotAllowedError struct {
	Path string
	Job  string
}

func (e *JobNotAllowedError) Error() string {
	return fmt.Sprintf("%s: job %s is outside the stage prefix", e.Path, e.Job)
}

func (e *JobNotAllowedError) Unwrap() error { return ErrJobNotAllowed }

func ResolveJob(job, stage string) string {
	return strings.ReplaceAll(job, StagePlaceholder, stage)
}

func CheckJobs(s Spec, stage string) error {
	for i := range s.Actions {
		if s.Actions[i].Kind != "fix" {
			continue
		}
		job := ResolveJob(s.Actions[i].Job, stage)
		if stage == "" || !strings.HasPrefix(job, "ceap-"+stage+"-") {
			return &JobNotAllowedError{Path: fmt.Sprintf("actions[%d].job", i), Job: job}
		}
	}
	return nil
}
