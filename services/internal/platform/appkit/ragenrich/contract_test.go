package ragenrich

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/appkit"
	"github.com/quannh0308/ceap/services/internal/platform/appkit/contracttest"
)

func TestRagEnrichKeepsTheAppContract(t *testing.T) {
	w := newWorld()
	seedCatalog(t, w)
	w.model.reply = `{"value": "ZINC LACE BOX", "citations": ["p1"], "confidence": 0.9}`
	gap, _ := json.Marshal(FillRequest{Index: "ceap-contract-catalog-fill", Subject: "22142", Field: "description", MinConfidence: 0.8})
	var m map[string]any
	_ = json.Unmarshal(gap, &m)
	body, _ := json.Marshal(app.ChannelRequest{Contract: app.Contract, ActionID: "a1", Kind: KindEnrich, Gap: m})
	w.vectors.indexes["ceap-contract-catalog-fill"] = w.vectors.indexes["ceap-dev-catalog-fill"]
	contracttest.Run(t, contracttest.Target{
		Manifest: contracttest.ReadManifest(t, "../../../../../apps/rag-enrich/app.yaml"),
		Request:  body, WantStatus: app.StatusFilled,
		Build: func(env contracttest.Env) contracttest.Handler {
			deps := w.deps()
			deps.Stage = env.Stage
			h := appkit.Handler{Secrets: env.Secrets, Stage: env.Stage, AppID: AppID, Keys: env.Keys, Now: env.Now, Act: func(ctx context.Context, req app.ChannelRequest) (app.ChannelReply, error) {
				return Act(ctx, deps, req)
			}}
			return h.HandleEvent
		},
	})
}
