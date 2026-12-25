package modelrecipe

import "encoding/json"

// judgedTrain is the part of a candidate train block's output that says how the winning version was made: the judge
// step's candidates and winner, its card and its split. It is the one place that reads that layout.
type judgedTrain struct {
	Candidates []struct {
		ID       string `json:"id"`
		Learner  string `json:"learner"`
		Backend  string `json:"backend"`
		Status   string `json:"status"`
		JobArn   string `json:"jobArn"`
		ModelKey string `json:"modelKey"`
	} `json:"candidates"`
	Measured struct {
		Winner string `json:"winner"`
	} `json:"measured"`
	Card  string `json:"card"`
	Split struct {
		Kind string `json:"kind"`
	} `json:"split"`
}

// MadeFromJudged is how a version a judge step picked was made, from its train block's output: the winner's learner,
// backend, job and model, the card and the split, for any backend. ok is false when the output names no winner.
func MadeFromJudged(data map[string]any) (Made, bool) {
	raw, err := json.Marshal(data)
	var j judgedTrain
	if err != nil || json.Unmarshal(raw, &j) != nil {
		return Made{}, false
	}
	for _, c := range j.Candidates {
		if c.ID == "" || (c.ID != j.Measured.Winner && c.Status != "won") {
			continue
		}
		m := Made{Learner: c.Learner, Backend: c.Backend, JobArn: c.JobArn, CardKey: j.Card, Split: j.Split.Kind}
		if c.ModelKey != "" {
			m.Artifacts = []string{c.ModelKey}
		}
		return m, true
	}
	return Made{}, false
}
