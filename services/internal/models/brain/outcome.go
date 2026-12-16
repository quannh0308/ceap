package brain

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/understand/home"
)

const OutcomeSK = "RESULT"

// CampaignOutcome is what one campaign run reached in each arm, kept so the brain can learn the campaign's uplift.
type CampaignOutcome struct {
	Action         string `json:"action"`
	Program        string `json:"program"`
	Run            string `json:"run"`
	Treated        int    `json:"treated"`
	Holdout        int    `json:"holdout"`
	TreatedAnswers int    `json:"treatedAnswers"`
	HoldoutAnswers int    `json:"holdoutAnswers"`
	RecordedAt     string `json:"recordedAt"`
}

func OutcomeKey(action, run string) string { return "OUTCOME#" + action + "#" + run }

// FindCampaign names the home campaign action a program runs, or "" when it runs none.
func FindCampaign(programID string) string {
	for _, a := range []string{home.ActionReviews, home.ActionPhotos, home.ActionQuestions} {
		if strings.HasPrefix(programID, a+"-") {
			return a
		}
	}
	return ""
}

func RecordOutcome(ctx context.Context, b home.BlobStore, o CampaignOutcome, now time.Time) error {
	o.RecordedAt = now.UTC().Format(time.RFC3339)
	body, err := json.Marshal(o)
	if err != nil {
		return fmt.Errorf("encode outcome of %s: %w", o.Program, err)
	}
	return b.PutBlob(ctx, OutcomeKey(o.Action, o.Run), OutcomeSK, body, now)
}
