package api

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/aws/aws-lambda-go/events"

	"github.com/quannh0308/ceap/services/internal/models/brain"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/config"
)

type countedRefresh struct{ asked int }

func (c *countedRefresh) RefreshModelsLater(context.Context) error {
	c.asked++
	return nil
}

func storedListFixture(t *testing.T) (*Server, homeFixture, *countedRefresh, *time.Time) {
	t.Helper()
	h, _ := newWorkbenchFixture(t)
	idx, _ := json.Marshal([]string{"shop_orders"})
	h.blobs.items[brain.IndexPK+"/"+brain.IndexSK] = idx
	later := &countedRefresh{}
	now := fixedNow
	h.deps.ModelsLater, h.deps.Now = later, func() time.Time { return now }
	return NewServer(config.Config{Stage: "dev"}, h.deps), h, later, &now
}

func listedCount(t *testing.T, s *Server) int {
	t.Helper()
	out, err := s.ListModels(context.Background(), gen.ListModelsRequestObject{})
	if err != nil {
		t.Fatal(err)
	}
	return len(out.(gen.ListModels200JSONResponse).Items)
}

func TestTheModelsListIsServedStoredUntilAChangeMarksIt(t *testing.T) {
	s, h, later, now := storedListFixture(t)
	if n := listedCount(t, s); n != 1 {
		t.Fatalf("first read builds the list: %d rows", n)
	}
	if _, ok := h.blobs.items[modelListPK+"/"+modelListPrefix+"all"]; !ok {
		t.Fatal("the first read stores the list")
	}
	delete(h.blobs.items, brain.IndexPK+"/"+brain.IndexSK)
	if n := listedCount(t, s); n != 1 {
		t.Fatalf("an unmarked read serves the stored list: %d rows", n)
	}
	*now = now.Add(time.Minute)
	s.ModelsChanged(context.Background(), true)
	if later.asked != 1 {
		t.Fatalf("a change asks for a fresh list once: %d", later.asked)
	}
	if n := listedCount(t, s); n != 0 {
		t.Fatalf("a person's change is never served stale: %d rows", n)
	}
	idx, _ := json.Marshal([]string{"shop_orders"})
	h.blobs.items[brain.IndexPK+"/"+brain.IndexSK] = idx
	*now = now.Add(time.Minute)
	s.ModelsChanged(context.Background(), false)
	if n := listedCount(t, s); n != 0 || later.asked != 2 {
		t.Fatalf("a system change serves the stored list while its build runs: %d rows, %d asks", n, later.asked)
	}
	if err := s.RefreshModels(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := listedCount(t, s); n != 1 {
		t.Fatalf("the fresh build serves the change: %d rows", n)
	}
}

func TestASystemChangeOutlivesItsGraceAndAStoredListAgesOut(t *testing.T) {
	s, h, later, now := storedListFixture(t)
	listedCount(t, s)
	delete(h.blobs.items, brain.IndexPK+"/"+brain.IndexSK)
	*now = now.Add(time.Minute)
	s.ModelsChanged(context.Background(), false)
	*now = now.Add(systemChangeGrace + time.Second)
	if n := listedCount(t, s); n != 0 {
		t.Fatalf("a list older than a system change past its grace is built again: %d rows", n)
	}
	idx, _ := json.Marshal([]string{"shop_orders"})
	h.blobs.items[brain.IndexPK+"/"+brain.IndexSK] = idx
	asked := later.asked
	*now = now.Add(modelListStale + time.Second)
	if n := listedCount(t, s); n != 0 || later.asked != asked+1 {
		t.Fatalf("an aging list is served and asks for a fresh one: %d rows, %d asks", n, later.asked)
	}
	*now = now.Add(modelListTooOld)
	if n := listedCount(t, s); n != 1 {
		t.Fatalf("a list past its age limit is built again: %d rows", n)
	}
}

func TestEveryEventButAnHTTPRequestOrAStreamMarksTheModelsList(t *testing.T) {
	for _, c := range []struct {
		name    string
		raw     string
		http    bool
		changed bool
	}{
		{"an HTTP request, whose writes the API marks", `{"requestContext":{"http":{"method":"POST"}}}`, true, false},
		{"an audit stream batch", `{"Records":[{"eventSource":"aws:dynamodb"}]}`, false, false},
		{"a schedule", `{"learnBrains":"weekly"}`, false, true},
	} {
		var out any = struct{}{}
		if c.http {
			out = events.APIGatewayV2HTTPResponse{StatusCode: http.StatusOK}
		}
		if got := changesModels(json.RawMessage(c.raw), out); got != c.changed {
			t.Errorf("%s: changed %v", c.name, got)
		}
	}
	s, _, later, _ := storedListFixture(t)
	route := RouteEvents(func(context.Context, events.APIGatewayV2HTTPRequest) (events.APIGatewayV2HTTPResponse, error) {
		return events.APIGatewayV2HTTPResponse{StatusCode: http.StatusOK}, nil
	}, s)
	if _, err := route(context.Background(), json.RawMessage(`{"modelsChanged":"a recipe flow ended"}`)); err != nil {
		t.Fatal(err)
	}
	if ch := s.readModelChanges(context.Background()); ch.System.IsZero() || later.asked != 1 {
		t.Fatalf("a recipe flow's end marks the list: %+v asks %d", ch, later.asked)
	}
}

func TestAPersonsWriteThroughTheAPIMarksTheModelsList(t *testing.T) {
	h, _ := newWorkbenchFixture(t)
	later := &countedRefresh{}
	h.deps.ModelsLater = later
	if code, _ := serve(t, h.deps, http.MethodPost, "/memos", `{"source":{"kind":"model","family":"shop_orders","id":"repurchase"}}`); code != http.StatusCreated {
		t.Fatalf("memo %d", code)
	}
	if later.asked != 0 {
		t.Fatal("a memo changes no model")
	}
	serve(t, h.deps, http.MethodPost, "/datasets", `{"id":"online_retail","format":"csv","fileName":"online_retail.csv"}`)
	if later.asked != 1 {
		t.Fatalf("a write that may change models asks for a fresh list: %d", later.asked)
	}
}

func TestAStoredReadOverItsBudgetCountsAsSlowAfterItRepeats(t *testing.T) {
	s, _, _, _ := storedListFixture(t)
	s.timeStoredRead(context.Background(), modelsRead, time.Second)
	for range slowPageRepeats - 1 {
		s.timeStoredRead(context.Background(), modelsRead, 4*time.Second)
	}
	if got := s.globalSlowPages(context.Background()); len(got) != 0 {
		t.Fatalf("a read within budget and too few slow reads list nothing: %+v", got)
	}
	s.timeStoredRead(context.Background(), modelsRead, 4*time.Second)
	if got := s.globalSlowPages(context.Background()); len(got) != 1 || got[0].Page != modelsRead || got[0].Ms != 4000 {
		t.Fatalf("a repeated slow stored read is listed: %+v", got)
	}
}

func TestAListAnotherBuildMadeIsServedWhileThisBuildMakesItsOwn(t *testing.T) {
	kept := storedModelList{Format: modelListFormat, Code: "old", BuiltFrom: fixedNow}
	if got := freshness(kept, true, modelChanges{}, fixedNow.Add(time.Minute), "new"); got != listAging {
		t.Fatalf("another build's list ages: %v", got)
	}
	if got := freshness(kept, true, modelChanges{}, fixedNow.Add(time.Minute), "old"); got != listFresh {
		t.Fatalf("this build's list is fresh: %v", got)
	}
}
