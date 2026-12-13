package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

var ErrNotAnItem = errors.New("the event is not an attention item")

var AttentionKinds = []string{"RunFailed", "ConnectionDisabled", "InstallFailed", "ConnectorStalled", "ReadoutDropped", "ModelDrifted"}

type envelope struct {
	Source     string          `json:"source"`
	DetailType string          `json:"detail-type"`
	Detail     json.RawMessage `json:"detail"`
}

type executionDetail struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Input  string `json:"input"`
	Error  string `json:"error"`
	Cause  string `json:"cause"`
}

func ReadItem(body []byte) (Item, error) {
	var e envelope
	if err := json.Unmarshal(body, &e); err != nil {
		return Item{}, fmt.Errorf("read event: %w", err)
	}
	if e.Source == "aws.states" {
		return readExecution(e.Detail)
	}
	if !contains(AttentionKinds, e.DetailType) {
		return Item{}, fmt.Errorf("%s: %w", e.DetailType, ErrNotAnItem)
	}
	var item Item
	if err := json.Unmarshal(e.Detail, &item); err != nil || item.ID == "" {
		return Item{}, fmt.Errorf("read %s: %w", e.DetailType, ErrNotAnItem)
	}
	item.Kind = e.DetailType
	return item, nil
}

func readExecution(raw json.RawMessage) (Item, error) {
	var d executionDetail
	if err := json.Unmarshal(raw, &d); err != nil || d.Name == "" {
		return Item{}, fmt.Errorf("read execution: %w", ErrNotAnItem)
	}
	var in struct {
		ProgramID string `json:"programId"`
		Mode      string `json:"mode"`
	}
	_ = json.Unmarshal([]byte(d.Input), &in)
	detail := fmt.Sprintf("Run %s (%s) of program %s ended %s. Error: %s. Cause: %s",
		d.Name, strings.ReplaceAll(in.Mode, "_", " "), in.ProgramID, d.Status, d.Error, clip(d.Cause))
	return Item{ID: "run-" + d.Name, Kind: "RunFailed", Subject: in.ProgramID, Detail: detail}, nil
}
