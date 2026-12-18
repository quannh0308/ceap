package api

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

func TestAMissingRunStartsOnceInTheBackgroundAndAFailedRunSaysWhy(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 18, 20, 0, 0, 0, time.UTC)
	inv := &payloadInvoker{}
	blobs := &memBlobs{items: map[string][]byte{}}
	s := NewServer(config.Config{}, Deps{Home: HomeDeps{Blobs: blobs}, AskLater: LambdaMiner{Client: inv, Function: "ceap-dev-api"}, Now: func() time.Time { return now }})
	in := askInput{f: home.Family{ID: "nyc_yellow"}, p: cube.Plan{Dataset: "nyc_yellow", Version: 2}, role: "operator"}

	for range 2 {
		if reason, err := s.askLater(ctx, in); err != nil || reason != AskingReason {
			t.Fatalf("reason %q, err %v", reason, err)
		}
	}
	if len(inv.payloads) != 1 || inv.payloads[0] != `{"askFamily":"nyc_yellow"}` {
		t.Fatalf("invokes %v", inv.payloads)
	}

	if err := s.putAskingMark(ctx, in, "athena timed out"); err != nil {
		t.Fatal(err)
	}
	if reason, _ := s.askLater(ctx, in); !strings.Contains(reason, "athena timed out") {
		t.Fatalf("failed run reason %q", reason)
	}
	now = now.Add(askingFor)
	if reason, _ := s.askLater(ctx, in); reason != AskingReason || len(inv.payloads) != 2 {
		t.Fatalf("after the wait %q, invokes %d", reason, len(inv.payloads))
	}
}

func TestAnAskFamilyEventRunsTheEngine(t *testing.T) {
	runs := &fakeScheduledRuns{}
	route := RouteEvents(nil, runs)
	if _, err := route(context.Background(), []byte(`{"askFamily":"telco"}`)); err != nil {
		t.Fatal(err)
	}
	if len(runs.asked) != 1 || runs.asked[0] != "telco" {
		t.Fatalf("asked %v", runs.asked)
	}
}
