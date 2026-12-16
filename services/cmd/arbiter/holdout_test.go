package main

import (
	"context"
	"fmt"
	"testing"

	"pgregory.net/rapid"

	"github.com/quannh0308/ceap/services/internal/act/chooser"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

func runLiveChoose(t testing.TB, deps chooseDeps) {
	t.Helper()
	if _, err := chooseActions(context.Background(), deps, chooseInput{RunID: runID, Mode: "live"}); err != nil {
		t.Fatal(err)
	}
}

func TestChooseLiveRunWritesHeldOutRowsAndCountsBothArms(t *testing.T) {
	deps, db, writer, events := buildDeps(t, 400)
	db.run["mode"] = stringValue(store.ModeLive)
	runLiveChoose(t, deps)
	held := 0
	for _, p := range writer.props {
		if p.Arm == chooser.ArmHoldout && p.Kind == chooser.KindNone {
			held++
		}
	}
	chosen := events.sent[3].(actionsChosen)
	if held == 0 || chosen.Holdout == nil || *chosen.Holdout != held || *chosen.Treated+held != 400 {
		t.Fatalf("held %d, event %+v", held, chosen)
	}
}

func TestChooseDryRunHasNoArms(t *testing.T) {
	deps, _, writer, events := buildDeps(t, 400)
	if _, err := chooseActions(context.Background(), deps, chooseInput{RunID: runID, Mode: "dry_run"}); err != nil {
		t.Fatal(err)
	}
	if len(writer.props) != 400 || events.sent[3].(actionsChosen).Holdout != nil {
		t.Fatalf("dry run split the gaps: %+v", events.sent[3])
	}
}

func TestHeldOutGapsNeverReachArbitrationOrExecution(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		n := rapid.IntRange(1, 300).Draw(rt, "gaps")
		prefix := rapid.StringMatching(`[a-z]{1,4}`).Draw(rt, "prefix")
		deps, db, _, _ := buildDeps(t, n)
		for i := range deps.gaps.(*fakeGaps).eligible {
			deps.gaps.(*fakeGaps).eligible[i].Subject = fmt.Sprintf("%s-%d", prefix, i)
		}
		db.run["mode"] = stringValue(store.ModeLive)
		runLiveChoose(t, deps)
		for kind, props := range deps.files.(*fakeFiles).written {
			for _, p := range props {
				if chooser.AssignArm("catalog-fill", p.Subject, 0.10) == chooser.ArmHoldout {
					rt.Fatalf("held-out subject %s sent to the %s executor", p.Subject, kind)
				}
			}
		}
	})
}
