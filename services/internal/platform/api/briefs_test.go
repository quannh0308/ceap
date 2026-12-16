package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/lambda"

	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/prove/readout"
	"github.com/quannh0308/ceap/services/internal/understand/brain"
	"github.com/quannh0308/ceap/services/internal/understand/brief"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

const shopBrief = "customer_id is one person. We want more reviews on products with none. Ask weekly at most. Any review within 30 days counts."

type fakeClaims struct{ err error }

func (f fakeClaims) ReadClaims(_ context.Context, text string, fam home.Family) ([]brief.Claim, error) {
	claims := []brief.Claim{
		{Kind: brief.KindDefinition, Text: "customer_id is one person", Sentence: "customer_id is one person.", Template: brief.TemplateIdentity, Table: "shop_customers", Column: "customer_id"},
		{Kind: brief.KindGoal, Text: "more reviews on products with none", Sentence: "We want more reviews on products with none.", Outcome: brain.ReviewText, Act: brief.ActReview},
		{Kind: brief.KindLimit, Sentence: "Ask weekly at most.", Setting: "cadence", Value: "weekly"},
		{Kind: brief.KindGoal, Text: "any review within 30 days", Sentence: "Any review within 30 days counts.", Table: "shop_reviews", Condition: `"review_score" IS NOT NULL`, HorizonDays: 30},
	}
	return brief.ValidateClaims(text, fam, claims), f.err
}

type briefQueries struct{ next readout.QueryRunner }

func (b briefQueries) RunQuery(ctx context.Context, sql string, params []string) ([]readout.Row, error) {
	switch {
	case strings.HasPrefix(sql, "SELECT count(*), count(DISTINCT"):
		return []readout.Row{{"1000", "1000", "960"}}, nil
	case strings.HasPrefix(sql, "SELECT count(*), count(h.k)"):
		return []readout.Row{{"1000", "620"}}, nil
	}
	return b.next.RunQuery(ctx, sql, params)
}

func newBriefFixture() (homeFixture, *recordingBrain) {
	h, jobs := newBrainFixture()
	h.deps.Briefs = fakeClaims{}
	h.deps.Readouts.Queries = briefQueries{next: h.queries}
	h.deps.Person = func(context.Context) string { return "a person" }
	return h, jobs
}

func goals(body map[string]any) map[string]map[string]any {
	out := map[string]map[string]any{}
	for _, p := range body["proposals"].([]any) {
		pp := p.(map[string]any)
		out[pp["goal"].(string)] = pp
	}
	return out
}

func TestDataOnlyModeProposesCEAPsOwnGoals(t *testing.T) {
	h, _ := newBriefFixture()
	code, body := serve(t, h.deps, http.MethodGet, "/datasets/shop_orders/brief", "")
	if code != http.StatusOK || body["mode"] != "data_only" || body["state"] != "none" {
		t.Fatalf("brief %d %v", code, body)
	}
	code, body = serve(t, h.deps, http.MethodGet, "/datasets/shop_orders/proposals", "")
	if code != http.StatusOK || body["mode"] != "data_only" || len(body["proposals"].([]any)) == 0 || body["reason"] == nil {
		t.Fatalf("proposals %d %v", code, body)
	}
	for _, p := range body["proposals"].([]any) {
		pp := p.(map[string]any)
		if pp["source"] != "data" || len(pp["assumptions"].([]any)) == 0 {
			t.Fatalf("proposal %v", pp)
		}
	}
	if _, ok := h.blobs.items[brief.GoalsKey("shop_orders")+"/LATEST"]; !ok {
		t.Fatal("goals were not stored")
	}
}

func TestABriefIsReadCheckedAndShapesTheProposals(t *testing.T) {
	h, jobs := newBriefFixture()
	code, body := serve(t, h.deps, http.MethodPut, "/datasets/shop_orders/brief", `{"text": "`+shopBrief+`"}`)
	if code != http.StatusOK || body["mode"] != "brief" || body["state"] != "ready" || body["version"] != 1.0 || body["author"] != "a person" {
		t.Fatalf("put %d %v", code, body)
	}
	claims := body["claims"].([]any)
	first := claims[0].(map[string]any)["check"].(map[string]any)
	if len(claims) != 4 || first["result"] != "contradicted" || !strings.Contains(first["detail"].(string), "1,000 customer_id values belong to 960 customer_unique_id values") {
		t.Fatalf("claims %v", claims)
	}
	if len(jobs.plans) != 1 || len(jobs.plans[0].Outcomes) != 4 || jobs.plans[0].Outcomes[3].Custom == nil {
		t.Fatalf("learn plans %+v", jobs.plans)
	}
	code, body = serve(t, h.deps, http.MethodGet, "/datasets/shop_orders/claims", "")
	if code != http.StatusOK || len(body["claims"].([]any)) != 4 {
		t.Fatalf("claims %d %v", code, body)
	}
	code, body = serve(t, h.deps, http.MethodGet, "/datasets/shop_orders/proposals", "")
	list := body["proposals"].([]any)
	top := list[0].(map[string]any)
	if code != http.StatusOK || body["mode"] != "brief" || top["source"] == "data" {
		t.Fatalf("proposals %d %v", code, body)
	}
	limits := top["limits"].([]any)
	if len(limits) != 1 || limits[0].(map[string]any)["enforced"] != true {
		t.Fatalf("limits %v", limits)
	}
	g := goals(body)
	if g["goal-any-review-within-30-days"]["outcome"].(map[string]any)["state"] != "learnable" {
		t.Fatalf("goal outcome %v", g["goal-any-review-within-30-days"])
	}
	code, body = serve(t, h.deps, http.MethodGet, "/datasets/shop_orders/brain", "")
	if code != http.StatusOK || len(body["models"].([]any)) != 4 {
		t.Fatalf("brain %d %v", code, body["models"])
	}
}

func TestDecisionsOnAProposal(t *testing.T) {
	h, _ := newBriefFixture()
	if code, body := serve(t, h.deps, http.MethodPut, "/datasets/shop_orders/brief", `{"text": "`+shopBrief+`"}`); code != http.StatusOK {
		t.Fatalf("put %d %v", code, body)
	}
	_, body := serve(t, h.deps, http.MethodGet, "/datasets/shop_orders/proposals", "")
	goal := body["proposals"].([]any)[0].(map[string]any)["goal"].(string)
	path := "/datasets/shop_orders/proposals/" + goal + "/decision"
	code, body := serve(t, h.deps, http.MethodPost, path, `{"decision": "edit", "cadence": "daily", "note": "daily is fine"}`)
	if code != http.StatusBadRequest || !strings.Contains(body["message"].(string), `daily breaks your limit "Ask weekly at most."`) {
		t.Fatalf("daily edit under a weekly limit %d %v", code, body)
	}
	code, body = serve(t, h.deps, http.MethodPost, path, `{"decision": "edit", "cadence": "weekly", "note": "weekly"}`)
	if code != http.StatusOK || body["state"] != "edited" {
		t.Fatalf("edit %d %v", code, body)
	}
	code, body = serve(t, h.deps, http.MethodPost, path, `{"decision": "accept"}`)
	decisions := body["decisions"].([]any)
	if code != http.StatusOK || body["state"] != "accepted" || len(decisions) != 2 {
		t.Fatalf("accept %d %v", code, body)
	}
	last := decisions[1].(map[string]any)
	if started, ok := last["started"].([]any); ok && len(started) != len(last["startedTitles"].([]any)) {
		t.Fatalf("started titles %v", last)
	}
	if code, body = serve(t, h.deps, http.MethodPost, "/datasets/shop_orders/proposals/no-such-goal/decision", `{"decision": "reject"}`); code != http.StatusNotFound {
		t.Fatalf("missing %d %v", code, body)
	}
	if code, body = serve(t, h.deps, http.MethodPost, path, `{"decision": "maybe"}`); code != http.StatusBadRequest {
		t.Fatalf("bad decision %d %v", code, body)
	}
	_, body = serve(t, h.deps, http.MethodGet, "/datasets/shop_orders/proposals", "")
	if goals(body)[goal]["state"] != "accepted" {
		t.Fatalf("state not kept: %v", goals(body)[goal])
	}
}

func TestBriefErrors(t *testing.T) {
	h, _ := newBriefFixture()
	long := strings.Repeat("a", brief.MaxChars+1)
	if code, body := serve(t, h.deps, http.MethodPut, "/datasets/shop_orders/brief", `{"text": "`+long+`"}`); code != http.StatusBadRequest {
		t.Fatalf("long %d %v", code, body)
	}
	if code, body := serve(t, h.deps, http.MethodPut, "/datasets/shop_orders/brief", `{"text": "   "}`); code != http.StatusBadRequest {
		t.Fatalf("blank %d %v", code, body)
	}
	h.deps.Briefs = fakeClaims{err: errors.New("throttled")}
	code, body := serve(t, h.deps, http.MethodPut, "/datasets/shop_orders/brief", `{"text": "`+shopBrief+`"}`)
	if code != http.StatusOK || body["state"] != "failed" || !strings.Contains(body["reason"].(string), "throttled") {
		t.Fatalf("failed read %d %v", code, body)
	}
	h.deps.Briefs = nil
	code, body = serve(t, h.deps, http.MethodPut, "/datasets/shop_orders/brief", `{"text": "`+shopBrief+`"}`)
	if code != http.StatusOK || body["state"] != "failed" || len(body["versions"].([]any)) != 2 {
		t.Fatalf("no model %d %v", code, body)
	}
	h.deps.Home.Blobs = nil
	if code, body := serve(t, h.deps, http.MethodPut, "/datasets/shop_orders/brief", `{"text": "x"}`); code != http.StatusConflict {
		t.Fatalf("no store %d %v", code, body)
	}
	if code, _ := serve(t, h.deps, http.MethodPost, "/datasets/shop_orders/proposals/x/decision", `{"decision": "reject"}`); code != http.StatusConflict {
		t.Fatalf("no store decision %d", code)
	}
	if code, body := serve(t, h.deps, http.MethodGet, "/datasets/shop_orders/claims", ""); code != http.StatusOK || body["mode"] != "data_only" {
		t.Fatalf("claims without store %d %v", code, body)
	}
}

type payloadInvoker struct{ payloads []string }

func (r *payloadInvoker) Invoke(_ context.Context, in *lambda.InvokeInput, _ ...func(*lambda.Options)) (*lambda.InvokeOutput, error) {
	r.payloads = append(r.payloads, string(in.Payload))
	return &lambda.InvokeOutput{}, nil
}

func TestABriefIsReadLaterOnTheStage(t *testing.T) {
	h, _ := newBriefFixture()
	inv := &payloadInvoker{}
	h.deps.BriefLater = LambdaMiner{Client: inv, Function: "ceap-dev-api"}
	code, body := serve(t, h.deps, http.MethodPut, "/datasets/shop_orders/brief", `{"text": "`+shopBrief+`"}`)
	if code != http.StatusOK || body["state"] != "reading" || len(inv.payloads) != 1 || inv.payloads[0] != `{"readBrief":"shop_orders"}` {
		t.Fatalf("put %d %v payloads %v", code, body, inv.payloads)
	}
	srv := NewServer(config.Config{}, h.deps)
	if err := srv.ReadBrief(context.Background(), "shop_orders"); err != nil {
		t.Fatal(err)
	}
	st, err := brief.ReadStored(context.Background(), h.blobs, "shop_orders")
	if err != nil || st.Read.State != brief.StateReady {
		t.Fatalf("read %+v err %v", st.Read, err)
	}
}

func TestActStepComesFromTheActions(t *testing.T) {
	waiting := buildActStep([]home.Action{{Kind: "check", State: home.StateSuggested}, {Kind: "check", State: home.StateSuggested}})
	if waiting.State != "waiting" || *waiting.Note != "2 checks suggested" {
		t.Fatalf("waiting %+v", waiting)
	}
	on := buildActStep([]home.Action{{Kind: home.KindStatus, State: home.StateRunning}, {Kind: home.KindCampaign, Title: "Daily review campaign", State: home.StateDone}, {Kind: "check", State: home.StateSuggested}})
	if on.State != "done" || *on.Note != "Status columns on; Daily review campaign: on; 1 check suggested" {
		t.Fatalf("on %+v", on)
	}
	if none := buildActStep(nil); none.Note != nil {
		t.Fatalf("none %+v", none)
	}
	raw, _ := json.Marshal(on)
	if !strings.Contains(string(raw), `"step":"act"`) {
		t.Fatal(string(raw))
	}
}
