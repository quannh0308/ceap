package slackask

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/appkit"
	"github.com/quannh0308/ceap/services/internal/platform/appkit/contracttest"
)

func TestSlackAskKeepsTheAppContract(t *testing.T) {
	body, _ := json.Marshal(app.ChannelRequest{Contract: app.Contract, ActionID: "a1", Kind: "ask", Config: map[string]string{"channel": "C1"}, Gap: map[string]any{"question": "q?"}})
	contracttest.Run(t, contracttest.Target{
		Manifest: contracttest.ReadManifest(t, "../../../../../apps/slack-ask/app.yaml"),
		Request:  body, WantStatus: app.StatusSent,
		Secrets: map[string]string{TokenKey: "xoxb-test"},
		Respond: func(req *http.Request) *http.Response {
			return contracttest.Reply(req, http.StatusOK, `{"ok":true,"channel":"C1","ts":"1.2"}`)
		},
		Build: func(env contracttest.Env) contracttest.Handler {
			deps := Deps{HTTP: env.HTTP, Secrets: env.Secrets, Stage: env.Stage, APIURL: DefaultAPIURL}
			h := appkit.Handler{Secrets: env.Secrets, Stage: env.Stage, AppID: AppID, Keys: env.Keys, Now: env.Now, Act: func(ctx context.Context, req app.ChannelRequest) (app.ChannelReply, error) {
				return PostAsk(ctx, deps, req)
			}}
			return h.HandleEvent
		},
	})
}
