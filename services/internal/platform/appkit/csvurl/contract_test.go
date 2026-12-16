package csvurl

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/appkit"
	"github.com/quannh0308/ceap/services/internal/platform/appkit/contracttest"
)

func TestCSVURLKeepsTheAppContract(t *testing.T) {
	body, _ := json.Marshal(app.ConnectorRequest{
		Contract: app.Contract, RunID: "r1", DatasetID: "d1", Version: 1, MaxBytes: 1 << 20,
		Upload: app.UploadTarget{URL: "https://landing.example.com/", Fields: map[string]string{"key": "uploads/d1"}},
		Config: map[string]string{URLKey: "https://raw.githubusercontent.com/o/r/main/data.csv"},
	})
	manifest := contracttest.ReadManifest(t, "../../../../../apps/csv-url-connector/app.yaml")
	contracttest.Run(t, contracttest.Target{
		Manifest: manifest, Request: body, WantStatus: app.StatusSent, ExtraHosts: []string{"landing.example.com"},
		Respond: func(req *http.Request) *http.Response {
			if req.Method == http.MethodGet {
				return contracttest.Reply(req, http.StatusOK, "a,b\n1,2\n")
			}
			return contracttest.Reply(req, http.StatusNoContent, "")
		},
		Build: func(env contracttest.Env) contracttest.Handler {
			deps := Deps{Transport: env.HTTP.Transport, Hosts: []string{"raw.githubusercontent.com"}, TempDir: t.TempDir()}
			h := appkit.ConnectorHandler{Secrets: env.Secrets, Stage: env.Stage, AppID: AppID, Fetch: func(ctx context.Context, req app.ConnectorRequest) (app.ChannelReply, error) {
				return PullCSV(ctx, deps, req)
			}}
			return h.HandleEvent
		},
	})
}
