package need

import (
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"
)

const (
	ChannelWebhook = "webhook"
	ChannelHandOff = "hand_off"
	TokenPrefix    = "NEED#"
	ReceiptDays    = 30
)

var (
	Channels         = []string{ChannelCopy, ChannelWebhook, ChannelHandOff}
	ownerAnswers     = []string{RequestAccepted, RequestDeclined}
	ErrBadOwner      = fmt.Errorf("bad owner channel: %w", ErrBadRequest)
	ErrNotNeedTarget = fmt.Errorf("the token is not for a data request: %w", ErrBadRequest)
)

// Owner is how a dataset's owner receives data requests.
type Owner struct {
	Channel    string
	URL        string
	SecretName string
}

type RequestRow struct {
	DatasetID    string   `json:"datasetId"`
	NeedID       string   `json:"needId"`
	What         string   `json:"what"`
	Why          string   `json:"why"`
	Rows         int64    `json:"rows"`
	Unlocks      []string `json:"unlocks"`
	Column       string   `json:"suggestedColumn,omitempty"`
	Type         string   `json:"suggestedType,omitempty"`
	Link         string   `json:"link"`
	Text         string   `json:"text"`
	ReceiptToken string   `json:"receiptToken"`
	ExpiresAt    string   `json:"expiresAt"`
}

func CheckOwner(o Owner) error {
	if !slices.Contains(Channels, o.Channel) {
		return fmt.Errorf("channel %q: %w", o.Channel, ErrBadOwner)
	}
	if o.Channel != ChannelWebhook {
		return nil
	}
	u, err := url.Parse(o.URL)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return fmt.Errorf("a webhook owner needs an https url: %w", ErrBadOwner)
	}
	return nil
}

func OwnerSecretName(stage, datasetID string) string {
	return fmt.Sprintf("ceap/%s/dataset/%s/owner", stage, datasetID)
}

func RequestFileKey(datasetID, needID string) string {
	return fmt.Sprintf("handoff/needs/%s/%s.jsonl", datasetID, strings.ReplaceAll(needID, ":", "-"))
}

func TokenRun(datasetID string) string {
	return TokenPrefix + datasetID
}

func ReadTokenTarget(runID string) (string, error) {
	id, ok := strings.CutPrefix(runID, TokenPrefix)
	if !ok || id == "" {
		return "", ErrNotNeedTarget
	}
	return id, nil
}

func BuildRequestRow(n Need, datasetID, link, token string, expires time.Time) RequestRow {
	row := RequestRow{DatasetID: datasetID, NeedID: n.ID, What: n.What, Why: n.Why, Rows: n.Rows, Unlocks: n.Unlocks,
		Link: link, Text: BuildRequestText(n, datasetID, link), ReceiptToken: token, ExpiresAt: expires.UTC().Format(time.RFC3339)}
	if n.Suggested != nil {
		row.Column, row.Type = n.Suggested.Column, n.Suggested.Type
	}
	return row
}

func EncodeRequestRow(row RequestRow) ([]byte, error) {
	body, err := json.Marshal(row)
	if err != nil {
		return nil, fmt.Errorf("encode data request %s: %w", row.NeedID, err)
	}
	return append(body, '\n'), nil
}

func AnswerRequest(n Need, answer, by string, now time.Time) (Request, error) {
	answer = strings.TrimSpace(answer)
	if n.Request == nil {
		return Request{}, fmt.Errorf("need %s has no request: %w", n.ID, ErrBadRequest)
	}
	if !slices.Contains(ownerAnswers, answer) {
		return Request{}, fmt.Errorf("a data request answer must be accepted or declined: %w", ErrBadRequest)
	}
	return SetRequest(n, answer, n.Request.Channel, by, now)
}
