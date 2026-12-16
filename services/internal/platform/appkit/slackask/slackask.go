package slackask

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/appkit"
)

const (
	AppID         = "slack-ask"
	TokenKey      = "bot_token"
	DefaultAPIURL = "https://slack.com/api"
)

var ErrNoChannel = errors.New("the config names no Slack channel")

type Deps struct {
	HTTP    *http.Client
	Secrets appkit.SecretReader
	Stage   string
	APIURL  string
}

type postReply struct {
	OK      bool   `json:"ok"`
	Error   string `json:"error"`
	Channel string `json:"channel"`
	TS      string `json:"ts"`
}

func PostAsk(ctx context.Context, deps Deps, req app.ChannelRequest) (app.ChannelReply, error) {
	channel := req.Config["channel"]
	if channel == "" {
		channel = req.Config["default_channel"]
	}
	if channel == "" {
		return appkit.FailReply(ErrNoChannel), nil
	}
	token, err := deps.Secrets.GetSecret(ctx, appkit.SecretName(deps.Stage, AppID, TokenKey))
	if err != nil {
		return app.ChannelReply{}, fmt.Errorf("read bot token: %w", err)
	}
	reply, err := postMessage(ctx, deps, string(token), buildMessage(channel, req))
	if err != nil {
		return appkit.SettleError(err)
	}
	if !reply.OK {
		return appkit.FailReply(fmt.Errorf("slack: %s", reply.Error)), nil
	}
	return appkit.SentReply(map[string]string{"channel": reply.Channel, "ts": reply.TS})
}

func buildMessage(channel string, req app.ChannelRequest) map[string]any {
	text := fmt.Sprintf("CEAP needs your answer about %v (%v).", req.Gap["subject"], req.Gap["field"])
	blocks := []map[string]any{{"type": "section", "text": map[string]string{"type": "mrkdwn", "text": text}}}
	if url, ok := req.Gap["answerUrl"].(string); ok && url != "" {
		button := map[string]any{"type": "button", "text": map[string]string{"type": "plain_text", "text": "Answer"}, "url": url, "action_id": "answer"}
		blocks = append(blocks, map[string]any{"type": "actions", "elements": []any{button}})
	}
	return map[string]any{
		"channel": channel, "text": text, "blocks": blocks,
		"metadata": map[string]any{"event_type": "ceap_action", "event_payload": map[string]string{"actionId": req.ActionID}},
	}
}

func postMessage(ctx context.Context, deps Deps, token string, msg map[string]any) (postReply, error) {
	body, err := json.Marshal(msg)
	if err != nil {
		return postReply{}, fmt.Errorf("encode message: %w", err)
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, deps.APIURL+"/chat.postMessage", bytes.NewReader(body))
	if err != nil {
		return postReply{}, fmt.Errorf("build slack request: %w", err)
	}
	r.Header.Set("Content-Type", "application/json; charset=utf-8")
	r.Header.Set("Authorization", "Bearer "+token)
	resp, err := deps.HTTP.Do(r)
	if err != nil {
		return postReply{}, fmt.Errorf("post to slack: %w: %w", app.ErrTransient, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if err := appkit.CheckStatus(resp, "post to slack"); err != nil {
		return postReply{}, err
	}
	var out postReply
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return postReply{}, fmt.Errorf("decode slack reply: %w", err)
	}
	return out, nil
}
