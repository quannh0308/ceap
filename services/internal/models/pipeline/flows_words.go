package pipeline

import "strings"

// FailureWords are the plain words and the next action for an error code.
type FailureWords struct {
	Words, Next string
}

var failureWords = map[string]FailureWords{
	"Glue.ConcurrentRunsExceededException": {"Another job of this kind was running.", "CEAP tries again on the next run."},
	"States.Timeout":                       {"The step took too long.", "Open the run and press Retry."},
	"budget_refused":                       {"Over the monthly limit for data jobs.", "Raise the limit in Settings or wait until the 1st of next month."},
	"estimate_failed":                      {"CEAP could not size this run.", "Open the run and press Retry."},
	"write_failed":                         {"CEAP could not save the results.", "Open the run and press Retry."},
	"no_contact":                           {"The data has no email or phone column.", "Add a contact column, or run it as a test."},
	"States.TaskFailed":                    {"A job in this step failed.", "Ask an engineer to open the engineer view."},
}

var genericFailure = FailureWords{"This step failed.", "Ask an engineer to open the engineer view."}

// WordFailure maps an error code, or a message that starts with one, to plain words and a next action.
func WordFailure(code string) FailureWords {
	if w, ok := failureWords[code]; ok {
		return w
	}
	for known, w := range failureWords {
		if code != "" && strings.Contains(code, known) {
			return w
		}
	}
	return genericFailure
}

// failStep marks a step failed with the plain words of its error code.
func failStep(s *FlowStep, code string) {
	w := WordFailure(code)
	s.State, s.Reason, s.Next = StepFailedState, w.Words, w.Next
}
