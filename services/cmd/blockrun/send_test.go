package main

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/act/arbiter"
	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

func personScores(n int) func(q string) ([][]string, error) {
	return func(q string) ([][]string, error) {
		if isQuery(q, "find_anomalies") {
			return nil, errNoTable
		}
		var rows [][]string
		for i := range n {
			rows = append(rows, []string{fmt.Sprintf("p%03d", i), fmt.Sprintf("0.%03d", 999-i)})
		}
		return rows, nil
	}
}

func sendOutput(t *testing.T, g *rig, res result) (runner.Envelope, []Unit) {
	t.Helper()
	env := g.output(t, res.carry[mr.BlockSend])
	return env, g.units(t, env, "targetList")
}

func TestAPersonRecipeSendSharesTheDayWithAnEmailProgram(t *testing.T) {
	g := newRig(t)
	rec := personRecipe(t, "people-route", mr.ApproveAcceptedVersion, "route")
	g.live(t, rec, nil)
	g.exec.connected[rec.RecipeID] = true
	g.lake.answer = personScores(30)
	var emails []arbiter.Pending
	for i := range 15 {
		emails = append(emails, arbiter.Pending{Action: store.Action{RunID: "email-run", ActionID: fmt.Sprintf("email-%d", i), ProgramID: "welcome",
			PersonKey: fmt.Sprintf("p%03d", i), Channel: "email", Kind: "ask"}})
	}
	if _, err := arbiter.ArbitrateBatch(context.Background(), g.budgets, arbiter.UTCDay(testNow), emails); err != nil {
		t.Fatal(err)
	}
	res := g.drive(t, scoreRun(rec, "r-people", mr.ModeRun))
	if res.state != mr.RunPassed {
		t.Fatalf("flow %s: %v", res.state, res.err)
	}
	env, list := sendOutput(t, g, res)
	emailed, deferred, sent := 0, 0, 0
	for _, u := range list {
		if u.Arm != mr.ArmTreated {
			continue
		}
		var i int
		_, _ = fmt.Sscanf(u.Key, "p%03d", &i)
		switch {
		case i < 15:
			emailed++
			if u.SendStatus != SendDeferred || u.DropReason != "BUDGET#shared#person:"+u.Key {
				t.Fatalf("the recipe send to an emailed person = %+v", u)
			}
			deferred++
		case u.SendStatus == SendDelivered:
			sent++
		}
	}
	if emailed == 0 || sent == 0 || env.Data["deferred"].(float64) != float64(deferred) || env.Data["sent"].(float64) != float64(sent) {
		t.Fatalf("emailed %d, sent %d, send %v", emailed, sent, env.Data)
	}
}

func TestTheEleventhZoneActionOfTheDayIsDeferred(t *testing.T) {
	g := newRig(t)
	rec := loadRecipe(t, "nyc-yellow-busy-zone-hours")
	rec.Approve = mr.ApproveAcceptedVersion
	rec.Blocks[mr.BlockSelect] = mr.Block{Source: "default", Version: 1, Settings: []byte(`{"rule":"top_n","n":11}`)}
	rec.Blocks[mr.BlockFilter] = mr.Block{Source: "default", Version: 1, Settings: []byte(`{"rules":[{"name":"zone one","rule":"rides >= 1000"}]}`)}
	g.live(t, rec, zonePairs)
	g.exec.connected[rec.RecipeID] = true
	g.lake.answer = forecastLake(busyZoneOne(forecastRows(10, 0)))
	res := g.drive(t, scoreRun(rec, "r-zone", mr.ModeRun))
	if res.state != mr.RunPassed {
		t.Fatalf("flow %s: %v", res.state, res.err)
	}
	env, list := sendOutput(t, g, res)
	deferred := 0
	for i := range list {
		if u := &list[i]; u.SendStatus == SendDeferred {
			deferred++
			if u.DropReason != "BUDGET#zone:1" || u.Arm != mr.ArmTreated {
				t.Fatalf("deferred %+v", *u)
			}
		}
	}
	if deferred != 1 || env.Data["sent"].(float64) != 10 {
		t.Fatalf("%d deferred, send %v", deferred, env.Data)
	}
}

func busyZoneOne(rows [][]string) [][]string {
	for _, r := range rows {
		if r[0] == "1" && r[3] == "rides" {
			r[4] = "5000"
		}
	}
	return rows
}

func firstTreated(list []Unit) string {
	for i := range list {
		if list[i].Arm == mr.ArmTreated {
			return list[i].Key
		}
	}
	return ""
}

// approveAndResume approves a parked run and drives its resume run, as the approve route starts it.
func (g *rig) approveAndResume(t *testing.T, rec mr.Recipe, runID string) result {
	t.Helper()
	ctx := context.Background()
	if err := g.store.ApproveRun(ctx, rec.RecipeID, mr.FlowScore, runID, "owner"); err != nil {
		t.Fatal(err)
	}
	in, err := g.store.ResumeInput(ctx, rec.RecipeID, mr.FlowScore, runID, runID+"-resume")
	if err != nil {
		t.Fatal(err)
	}
	return g.drive(t, in)
}

func TestAnEveryRunRecipeSendsOnlyAfterApprovalThroughTheResumeRun(t *testing.T) {
	g := newRig(t)
	rec := personRecipe(t, "people-every-run", mr.ApproveEveryRun, "route")
	g.live(t, rec, nil)
	g.exec.connected[rec.RecipeID] = true
	g.lake.answer = personScores(20)
	res := g.drive(t, scoreRun(rec, "r-wait", mr.ModeRun))
	if res.state != "parked" || g.invokes != 0 {
		t.Fatalf("an every_run recipe did %s with %d executor calls before approval", res.state, g.invokes)
	}
	lists, err := world.Send.Lists.Lists(context.Background(), rec.RecipeID)
	if err != nil || len(lists) != 1 || lists[0].SendState != stateWaiting || lists[0].Sent != 0 {
		t.Fatalf("waiting list %+v %v", lists, err)
	}
	_, waiting := sendOutput(t, g, res)
	gone := firstTreated(waiting)
	g.optOuts.out[gone] = true
	res = g.approveAndResume(t, rec, "r-wait")
	if res.state != mr.RunPassed || g.invokes == 0 {
		t.Fatalf("resume %s: %v, %d calls", res.state, res.err, g.invokes)
	}
	env, sent := sendOutput(t, g, res)
	for i := range sent {
		if u := &sent[i]; u.Key == gone && (u.SendStatus != SendDropped || u.DropReason != ReasonOptedOut) {
			t.Fatalf("the person who opted out while the list waited = %+v", *u)
		}
	}
	lists, _ = world.Send.Lists.Lists(context.Background(), rec.RecipeID)
	if env.Data["sent"].(float64) == 0 || len(lists) != 1 || lists[0].SendState != stateSent || lists[0].RunID != "r-wait" {
		t.Fatalf("after approval: %v, lists %+v", env.Data, lists)
	}
}

func TestAForcedTransientFailureIsRetriedAndLandsInTheDeliveredList(t *testing.T) {
	g := newRig(t)
	rec := personRecipe(t, "people-retry", mr.ApproveAcceptedVersion, "route")
	g.live(t, rec, nil)
	g.exec.connected[rec.RecipeID] = true
	g.lake.answer = personScores(5)
	in := scoreRun(rec, "r-retry", mr.ModeRun)
	in.Stub = &mr.StubPlan{TransientFails: map[string]int{"send_executor": 2}}
	res := g.drive(t, in)
	if res.state != mr.RunPassed {
		t.Fatalf("flow %s: %v", res.state, res.err)
	}
	env, _ := sendOutput(t, g, res)
	if env.Data["retried"].(float64) != 2 || g.invokes != 1 || g.sleeps[0] != SendBackoff[0] || g.sleeps[1] != SendBackoff[1] {
		t.Fatalf("send %v, %d calls, sleeps %v", env.Data, g.invokes, g.sleeps)
	}
	var delivered Snapshot
	if err := g.lake.GetJSON(context.Background(), env.Data["delivered"].(string), &delivered); err != nil {
		t.Fatal(err)
	}
	if len(delivered.Units) == 0 || len(delivered.Units) != int(env.Data["sent"].(float64)) {
		t.Fatalf("delivered %d, sent %v", len(delivered.Units), env.Data["sent"])
	}
}

func TestAnOptedOutPersonIsDroppedAndAFailedSendKeepsItsReason(t *testing.T) {
	g := newRig(t)
	rec := personRecipe(t, "people-drop", mr.ApproveAcceptedVersion, "route")
	g.live(t, rec, nil)
	g.exec.connected[rec.RecipeID] = true
	g.lake.answer = personScores(40)
	res := g.drive(t, scoreRun(rec, "r-first", mr.ModeRun))
	_, list := sendOutput(t, g, res)
	var treated []string
	for _, u := range list {
		if u.Arm == mr.ArmTreated {
			treated = append(treated, u.Key)
		}
	}
	if len(treated) < 2 {
		t.Fatalf("only %d treated", len(treated))
	}
	g.optOuts.out[treated[0]] = true
	g.failOnce = map[string]bool{treated[1]: true}
	g.budgets.used = map[string]int{}
	res = g.drive(t, scoreRun(rec, "r-second", mr.ModeRun))
	env, list := sendOutput(t, g, res)
	status := map[string]Unit{}
	for _, u := range list {
		status[u.Key] = u
	}
	filter := g.output(t, res.carry[mr.BlockFilter])
	if filter.Data["rejectedBy"].(map[string]any)[ReasonOptedOut] == nil {
		t.Fatalf("the filter kept the opted-out person: %v", filter.Data["rejectedBy"])
	}
	if u := status[treated[1]]; u.SendStatus != SendFailed || u.DropReason != "delivery_failed" || env.Data["failedCount"].(float64) != 1 {
		t.Fatalf("failed row %+v, send %v", u, env.Data)
	}
}

func TestARouteThatIsNotConnectedSendsNothing(t *testing.T) {
	g := newRig(t)
	rec := personRecipe(t, "people-unconnected", mr.ApproveAcceptedVersion, "route")
	g.live(t, rec, nil)
	g.lake.answer = personScores(5)
	res := g.drive(t, scoreRun(rec, "r-unconnected", mr.ModeRun))
	if res.state != mr.RunFailed || g.invokes != 0 || !strings.Contains(fmt.Sprint(res.err), "connect the owner-webhook route") {
		t.Fatalf("%s %v %d", res.state, res.err, g.invokes)
	}
}
