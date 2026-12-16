package githubroute

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/appkit"
	"github.com/quannh0308/ceap/services/internal/platform/appkit/contracttest"
)

func TestGitHubRouteKeepsTheAppContract(t *testing.T) {
	body, _ := json.Marshal(app.ChannelRequest{Contract: app.Contract, ActionID: "a1", Kind: "route", Config: map[string]string{"repo": "owner/repo"}, Gap: map[string]any{"field": "x"}})
	contracttest.Run(t, contracttest.Target{
		Manifest: contracttest.ReadManifest(t, "../../../../../apps/github-route/app.yaml"),
		Request:  body, WantStatus: app.StatusSent,
		Secrets: map[string]string{TokenKey: "ghp-test"},
		Respond: func(req *http.Request) *http.Response {
			if req.Method == http.MethodGet {
				return contracttest.Reply(req, http.StatusOK, `[]`)
			}
			return contracttest.Reply(req, http.StatusCreated, `{"number":7,"html_url":"https://github.com/owner/repo/issues/7"}`)
		},
		Build: func(env contracttest.Env) contracttest.Handler {
			deps := Deps{HTTP: env.HTTP, Secrets: env.Secrets, Stage: env.Stage, APIURL: DefaultAPIURL}
			h := appkit.Handler{Secrets: env.Secrets, Stage: env.Stage, AppID: AppID, Keys: env.Keys, Now: env.Now, Act: func(ctx context.Context, req app.ChannelRequest) (app.ChannelReply, error) {
				return RouteGap(ctx, deps, req)
			}}
			return h.HandleEvent
		},
	})
}
