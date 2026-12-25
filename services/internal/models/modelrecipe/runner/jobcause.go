package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
)

const (
	envGlueLogGroup   = "CEAP_GLUE_LOG_GROUP"
	sageMakerLogGroup = "/aws/sagemaker/TrainingJobs"
	ownedMark         = "permanent: "
)

// jobRun is the part of a Glue job run or a SageMaker training job description a failed step's cause carries.
type jobRun struct {
	JobName        string `json:"JobName"`
	ID             string `json:"Id"`
	JobRunState    string `json:"JobRunState"`
	Timeout        int    `json:"Timeout"`
	TrainingJob    string `json:"TrainingJobName"`
	TrainingJobArn string `json:"TrainingJobArn"`
	Status         string `json:"TrainingJobStatus"`
	Secondary      string `json:"SecondaryStatus"`
	FailureReason  string `json:"FailureReason"`
	Resource       struct {
		InstanceType string `json:"InstanceType"`
	} `json:"ResourceConfig"`
	Stopping struct {
		MaxRuntimeInSeconds int `json:"MaxRuntimeInSeconds"`
	} `json:"StoppingCondition"`
	Hyper     map[string]string `json:"HyperParameters"`
	StartedAt json.RawMessage   `json:"TrainingStartTime"`
}

// jobCause is the cause of a step that stopped on a Glue or SageMaker job, in words, and the console page of that
// job's own log stream; ok is false when the failure is not a job's description.
func jobCause(raw json.RawMessage) (words string, link mr.LogLink, ok bool) {
	var e struct {
		Cause string `json:"Cause"`
	}
	var j jobRun
	if json.Unmarshal(raw, &e) != nil || json.Unmarshal([]byte(e.Cause), &j) != nil {
		return "", mr.LogLink{}, false
	}
	switch {
	case j.JobRunState != "" && j.JobName != "":
		return glueWords(j), mr.LogLink{Label: "Log of the Glue job " + j.JobName, URL: logPage(os.Getenv(envGlueLogGroup), j.ID)}, true
	case j.TrainingJob != "":
		return trainingWords(j), mr.LogLink{Label: "Log of the SageMaker job " + j.TrainingJob, URL: logPage(sageMakerLogGroup, trainingStream(j))}, true
	}
	return "", mr.LogLink{}, false
}

func glueWords(j jobRun) string {
	switch j.JobRunState {
	case "TIMEOUT":
		return fmt.Sprintf("the Glue job %s ran past its %d-minute time limit, so the step stopped", j.JobName, j.Timeout)
	case "STOPPED":
		return fmt.Sprintf("the Glue job %s was stopped before it ended", j.JobName)
	}
	return fmt.Sprintf("the Glue job %s failed; its log has the reason", j.JobName)
}

func trainingWords(j jobRun) string {
	why := strings.ToLower(j.FailureReason)
	switch {
	case strings.Contains(why, "more memory") || strings.Contains(why, "out of memory"):
		return fmt.Sprintf("the machine was too small: the SageMaker training job %s ran on %s, which has %s GB, and CEAP had estimated it needs about %s GB, but the data it read needed more memory than that machine has",
			j.TrainingJob, j.Resource.InstanceType, j.Hyper["machineGb"], j.Hyper["memoryGb"])
	case j.Secondary == "MaxRuntimeExceeded":
		return fmt.Sprintf("the SageMaker training job %s ran past its time limit of %d minutes, so SageMaker stopped it", j.TrainingJob, j.Stopping.MaxRuntimeInSeconds/60)
	}
	return fmt.Sprintf("the SageMaker training job %s ended %s; its log has the reason", j.TrainingJob, strings.ToLower(j.Status))
}

// trainingStream is the job's own stream, <job>/algo-1-<start epoch>, or the job's name as a prefix when it never started.
func trainingStream(j jobRun) string {
	var ms float64
	var iso string
	switch {
	case json.Unmarshal(j.StartedAt, &ms) == nil && ms > 0:
		if ms > 1e11 {
			ms /= 1000
		}
		return fmt.Sprintf("%s/algo-1-%d", j.TrainingJob, int64(ms))
	case json.Unmarshal(j.StartedAt, &iso) == nil && iso != "":
		if t, err := time.Parse(time.RFC3339Nano, iso); err == nil {
			return fmt.Sprintf("%s/algo-1-%d", j.TrainingJob, t.Unix())
		}
	}
	return j.TrainingJob
}

// logPage is the CloudWatch console page of one log stream of a group, in this stage's region; "" when either is unknown.
func logPage(group, stream string) string {
	region := os.Getenv("AWS_REGION")
	if group == "" || stream == "" || region == "" {
		return ""
	}
	esc := func(s string) string {
		return strings.ReplaceAll(strings.ReplaceAll(url.QueryEscape(s), "+", "%20"), "%", "$25")
	}
	return fmt.Sprintf("https://%s.console.aws.amazon.com/cloudwatch/home?region=%s#logsV2:log-groups/log-group/%s/log-events/%s", region, region, esc(group), esc(stream))
}

// recordFailedStep writes the record of the step a job stopped, when the step wrote none of its own: failed, with the
// cause and the job's log page, so the run's page shows where it stopped and why.
func (r *Runner) recordFailedStep(ctx context.Context, in mr.FlowInput, block, words string, link mr.LogLink) {
	run, err := r.Store.JoinedRun(ctx, in.RecipeID, in.Flow, in.RunID)
	if err != nil || block == "" {
		return
	}
	if st, ok := run.Blocks[block]; ok && st.State == mr.RunFailed {
		return
	}
	st := mr.BlockState{State: mr.RunFailed, Sentence: words}
	if link.URL != "" {
		st.Ran = &mr.Ran{Logs: []mr.LogLink{link}}
	}
	_ = r.Store.SetBlock(ctx, in, block, st)
}
