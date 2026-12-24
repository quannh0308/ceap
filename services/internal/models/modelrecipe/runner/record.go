package runner

import (
	"os"
	"strconv"

	"github.com/quannh0308/ceap/services/internal/platform/touch"
)

// maxFact is the longest output value the run record keeps as a fact; a longer one stays in the block's output only.
const maxFact = 80

// ranOn is what ran a block: a Glue job by its job name, else this Lambda function by its own name.
type ranOn struct {
	kind, resource string
	rec            *touch.Recorder
}

// ranBy is what ran a block, with the recorder of the AWS calls it made.
func ranBy(h Handler, rec *touch.Recorder) ranOn {
	switch h.Kind {
	case KindGlue:
		return ranOn{KindGlue, h.Job, rec}
	case "":
		return ranOn{rec: rec}
	}
	return ranOn{KindLambda, os.Getenv("AWS_LAMBDA_FUNCTION_NAME"), rec}
}

// outputRecord keeps what a block's own output data says in the run record: the tables it wrote, by field, and its
// short scalar values, so a page reads them without opening the output.
func outputRecord(data map[string]any) (tables, facts map[string]string) {
	for k, v := range data {
		switch x := v.(type) {
		case map[string]any:
			if t, ok := x["table"].(string); ok && t != "" {
				tables = put(tables, k, t)
			}
		case string:
			if x != "" && len(x) <= maxFact {
				facts = put(facts, k, x)
			}
		case bool:
			facts = put(facts, k, strconv.FormatBool(x))
		case float64:
			facts = put(facts, k, strconv.FormatFloat(x, 'f', -1, 64))
		case int:
			facts = put(facts, k, strconv.Itoa(x))
		case int64:
			facts = put(facts, k, strconv.FormatInt(x, 10))
		}
	}
	return tables, facts
}

// reasonsOf is how many units a block set aside by each reason: the handler's own count, else the rejectedBy field of
// the output a Glue job wrote.
func reasonsOf(rejected map[string]int64, data map[string]any) map[string]int64 {
	if len(rejected) > 0 {
		return rejected
	}
	by, _ := data["rejectedBy"].(map[string]any)
	var out map[string]int64
	for k, v := range by {
		if n, ok := v.(float64); ok && n > 0 {
			if out == nil {
				out = map[string]int64{}
			}
			out[k] = int64(n)
		}
	}
	return out
}

func put(m map[string]string, k, v string) map[string]string {
	if m == nil {
		m = map[string]string{}
	}
	m[k] = v
	return m
}
