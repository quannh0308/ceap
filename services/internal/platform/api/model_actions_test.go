package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/athena"
	"github.com/aws/aws-sdk-go-v2/service/athena/types"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/athenarun"
	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
)

func peakProposal() *cube.PeakPush {
	at := time.Date(2017, 1, 3, 18, 0, 0, 0, time.UTC)
	return &cube.PeakPush{Kind: cube.KindPeakPush, PlanID: "pp-ab3bfbb2b9e5a8e7", State: cube.StateProposed, Route: "webhook", LeadMinutes: 45,
		Slots: []cube.PeakSlot{{Zone: "162", Name: "Midtown East", At: at, SendAt: at.Add(-45 * time.Minute), Rides: 797, Held: "236", HeldName: "Upper East Side North",
			Text: "Heavy traffic expected in Midtown East around 18:00. Trips may be slow. Leave earlier or plan another way."}},
		Control: []string{"236"}, Text: "Warn riders before forecast traffic peaks."}
}

func warningProposal(cards int64) *cube.RiskyMerchant {
	return &cube.RiskyMerchant{Kind: cube.KindWarning, PlanID: "mw-card_history-8-5192", MCC: "5192", Type: "sellers with merchant code 5192", Cards: cards,
		Holdout: 0.5, Message: "We saw unusual activity at some sellers with merchant code 5192 sellers. Check your recent payments and tell us if one is not yours."}
}

func TestTheTopModelActionLeadsTheSuggestedActions(t *testing.T) {
	h := newHomeFixture()
	body, _ := json.Marshal(Proposals{Peak: peakProposal()})
	h.blobs.items[proposalPrefix+"nyc_yellow/VERSION#000002"] = body
	s := &Server{deps: h.deps}
	list := s.leadWithModel(context.Background(), "nyc_yellow", 2, []cube.BusinessAction{{ID: "busy-zones", Rank: 1, Title: "Guide riders away from busy zones"}})
	if len(list) != 2 || list[0].ID != "pp-ab3bfbb2b9e5a8e7" || list[0].Rank != 1 || list[1].Rank != 2 || list[0].Peak == nil {
		t.Fatalf("list %+v", list)
	}
	if other := s.leadWithModel(context.Background(), "nyc_yellow", 3, list[1:]); len(other) != 1 {
		t.Fatalf("another version's proposal led: %+v", other)
	}
}

func TestAPeakPushWithAFailedPowerCheckCannotBeAccepted(t *testing.T) {
	a := peakProposal().Action()
	g := passingGuidance()
	if ok, why := acceptCheck(a, &g); !ok || why != "" {
		t.Fatalf("a passing plan %v %q", ok, why)
	}
	g.Power.Passed, g.Power.Text = false, "a 5% effect is below what 4 weeks can see"
	if ok, why := acceptCheck(a, &g); ok || !strings.Contains(why, "power check") {
		t.Fatalf("a failed power check %v %q", ok, why)
	}
	if ok, _ := acceptCheck(a, nil); ok {
		t.Fatal("a plan with no pairs was acceptable")
	}
	if ok, _ := acceptCheck(warningProposal(0).Action(), nil); ok {
		t.Fatal("a warning with no cards was acceptable")
	}
	if ok, _ := acceptCheck(warningProposal(1504).Action(), nil); !ok {
		t.Fatal("a warning with cards was refused")
	}
}

func TestAnAcceptedPeakPushBecomesAManualProgramThatPassesItsRules(t *testing.T) {
	plan := peakPlan(cube.Plan{Dataset: "nyc_yellow", Place: "pu_location_id"}, peakProposal())
	b, err := program.PeakPushBundle(plan)
	if err != nil {
		t.Fatal(err)
	}
	if problems, _ := program.ValidateRules(b); len(problems) > 0 {
		t.Fatalf("rules %+v", problems)
	}
	if b.Spec.Subject != "pu_location_id" || b.Spec.Schedule != program.ScheduleManual || b.Spec.Approve != "every_run" || !strings.Contains(b.Spec.Actions[0].Arguments["plan"], `"control":["236"]`) {
		t.Fatalf("spec %+v", b.Spec)
	}
	if plan.Slots[0].SendAt != "2017-01-03T17:15:00Z" {
		t.Fatalf("send time %+v", plan.Slots[0])
	}
}

func TestTheAcceptSaysNothingWasSent(t *testing.T) {
	for _, routeSet := range []bool{false, true} {
		if text := acceptText("peak-push-nyc-yellow", routeSet); !strings.Contains(text, "Nothing was sent") {
			t.Fatalf("route %v: %q", routeSet, text)
		}
	}
	if s := (&Server{}); s.routeSet(context.Background(), "peak-push-nyc-yellow") {
		t.Fatal("a stage with no executor store has a route")
	}
}

func TestAcceptingAPlanTheShownVersionDoesNotHoldIsNotFound(t *testing.T) {
	h := newHomeFixture()
	h.deps.Person = func(context.Context) string { return "owner" }
	h.deps.IsAppApprover = func(context.Context) bool { return true }
	code, got := serve(t, h.deps, http.MethodPost, "/families/shop_orders/actions/pp-0123456789abcdef/accept", "")
	if code != http.StatusConflict && code != http.StatusNotFound {
		t.Fatalf("accept %d %v", code, got)
	}
	if _, kept := h.blobs.items[acceptedPrefix+"shop_orders/pp-0123456789abcdef"]; kept {
		t.Fatal("a refused accept was kept")
	}
}

func TestAddAcceptMarksAnAcceptedPlan(t *testing.T) {
	h := newHomeFixture()
	rec, _ := json.Marshal(acceptedPlan{PlanID: "pp-ab3bfbb2b9e5a8e7", Program: "peak-push-nyc-yellow", ProgramVersion: 1, By: "owner", At: "2026-12-19T20:00:00Z"})
	h.blobs.items[acceptedPrefix+"nyc_yellow/pp-ab3bfbb2b9e5a8e7"] = rec
	s := &Server{deps: h.deps}
	actions := []cube.BusinessAction{{ID: "other"}, peakProposal().Action()}
	out := []gen.BusinessAction{{Id: "other"}, {Id: "pp-ab3bfbb2b9e5a8e7", Peak: &gen.PeakPushPlan{State: "proposed"}}}
	g := passingGuidance()
	if err := s.addAccept(context.Background(), "nyc_yellow", &g, actions, out); err != nil {
		t.Fatal(err)
	}
	if out[0].Accept != nil || out[1].Accept == nil || !out[1].Accept.Can || out[1].Peak.State != "accepted" || *out[1].Accept.Program != "peak-push-nyc-yellow" {
		t.Fatalf("out %+v %+v", out[0], out[1].Accept)
	}
}

type oneRowAthena struct{}

func (oneRowAthena) StartQueryExecution(context.Context, *athena.StartQueryExecutionInput, ...func(*athena.Options)) (*athena.StartQueryExecutionOutput, error) {
	return &athena.StartQueryExecutionOutput{QueryExecutionId: aws.String("q1")}, nil
}

func (oneRowAthena) GetQueryExecution(context.Context, *athena.GetQueryExecutionInput, ...func(*athena.Options)) (*athena.GetQueryExecutionOutput, error) {
	return &athena.GetQueryExecutionOutput{QueryExecution: &types.QueryExecution{Status: &types.QueryExecutionStatus{State: types.QueryExecutionStateSucceeded}}}, nil
}

func (oneRowAthena) GetQueryResults(context.Context, *athena.GetQueryResultsInput, ...func(*athena.Options)) (*athena.GetQueryResultsOutput, error) {
	row := func(v string) types.Row { return types.Row{Data: []types.Datum{{VarCharValue: aws.String(v)}}} }
	return &athena.GetQueryResultsOutput{ResultSet: &types.ResultSet{Rows: []types.Row{row("_col0"), row("true")}}}, nil
}

func TestAthenaRowsKeepsTheOnlyRowOfAOneRowAnswer(t *testing.T) {
	s := &Server{deps: Deps{FreeAsk: FreeAskDeps{Athena: athenarun.Runner{Client: oneRowAthena{}, Sleep: func(context.Context, time.Duration) error { return nil }}}}}
	rows, err := s.athenaRows(context.Background(), "SELECT 'true'")
	if err != nil || len(rows) != 1 || rows[0][0] != "true" {
		t.Fatalf("rows %v %v", rows, err)
	}
}

type unitOwners struct{ put []org.Owner }

func (u *unitOwners) GetOwner(_ context.Context, kind, id string) (org.Owner, bool, error) {
	return org.Owner{Kind: kind, ID: id, Unit: "taxi-team"}, kind == "dataset" && id == "nyc_yellow", nil
}

func (u *unitOwners) PutOwner(_ context.Context, o org.Owner) error {
	u.put = append(u.put, o)
	return nil
}

func TestAnAcceptedProgramIsOwnedByTheFamilysUnit(t *testing.T) {
	o := &unitOwners{}
	s := &Server{deps: Deps{Imports: ImportDeps{Owners: o, Claims: o}, Now: func() time.Time { return fixedNow }}}
	if err := s.claimProgram(context.Background(), "nyc_yellow", "peak-push-nyc-yellow"); err != nil {
		t.Fatal(err)
	}
	if len(o.put) != 1 || o.put[0].Kind != "program" || o.put[0].ID != "peak-push-nyc-yellow" || o.put[0].Unit != "taxi-team" {
		t.Fatalf("owners %+v", o.put)
	}
}
