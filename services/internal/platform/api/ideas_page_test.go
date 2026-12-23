package api

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/prove/readout"
)

type storedIdeas struct{ rows []readout.Row }

func (q storedIdeas) RunQuery(context.Context, string, []string) ([]readout.Row, error) {
	return q.rows, nil
}

func ideaRow(id, claim, verdict, text, reason, novel, checks string) readout.Row {
	return readout.Row{id, claim, "trend", verdict, text, "0.5", "0.05", reason, novel, checks}
}

func ideasServer(t *testing.T, rows []readout.Row) *Server {
	t.Helper()
	ctx := context.Background()
	_, h, _, _ := newSweepFixture(t)
	s0 := NewServer(config.Config{}, h.deps)
	f, _, err := s0.loadFamily(ctx, "taxi_trips")
	if err != nil {
		t.Fatal(err)
	}
	p, _, _ := s0.storyMember(ctx, f)
	run := json.RawMessage(fmt.Sprintf(`{"dataset":%q,"version":%d,"finder":"ideas","runId":"jr_1","state":"succeeded","at":"2026-12-19T10:00:00Z","judge":{"name":"novel_held","value":2,"bar":3,"passed":false}}`, p.Dataset, p.Version))
	h.deps.Home.Blobs = runBlobs{memBlobs: h.blobs, runs: []json.RawMessage{run}}
	h.deps.Readouts.Queries = storedIdeas{rows}
	return NewServer(config.Config{}, h.deps)
}

func TestAStoredRunIsReadUnderTodaysIdeaRulesAndThePageCountsTheCheckedList(t *testing.T) {
	share := `[{"plan":{"table":"t","measures":[{"name":"kind","measure":"share:tip_flag/rows"}],"filters":[{"column":"payment","op":"=","value":"cash"}]},"expect":"up"}]`
	rows := []readout.Row{
		ideaRow("h1", "Cash rides grow as a share of all rides", "held", "Kind where payment = cash went from 2.0% for 2016-01 to 3.0% for 2016-06 (+50.0%).", "", "true", share),
		ideaRow("h2", "Rides grow", "held", "Rides went from 1,000 for 2016-01 to 1,600 for 2016-06 (+60.0%).", "", "true", "[]"),
		ideaRow("h3", "Trips grow", "held", "Rides went from 1,000 for 2016-01 to 1,600 for 2016-06 (+60.0%).", "", "true", "[]"),
		ideaRow("h4", "Mean trip time rises", "cannot_check", "", `the plan's result is not a number: strconv.ParseFloat: parsing "": invalid syntax strconv.ParseFloat: parsing "": invalid syntax`, "false", "[]"),
	}
	s := ideasServer(t, rows)
	res, err := s.GetHypotheses(context.Background(), gen.GetHypothesesRequestObject{Id: "taxi_trips"})
	if err != nil {
		t.Fatal(err)
	}
	out := res.(gen.GetHypotheses200JSONResponse)
	got := map[string]gen.Hypothesis{}
	for _, h := range out.Items {
		got[h.Id] = h
	}
	if got["h1"].Verdict != gen.CannotCheck || !strings.Contains(derefText(got["h1"].Reason), "share of tip flag") {
		t.Fatalf("a share claim read on another share is taken back: %+v", got["h1"])
	}
	if got["h2"].Verdict != gen.Held || got["h3"].Verdict != gen.Repeat || out.NovelHeld != 1 {
		t.Fatalf("two held ideas on one set of numbers are one idea: %+v %+v novel %d", got["h2"], got["h3"], out.NovelHeld)
	}
	if r := derefText(got["h4"].Reason); r != "the plan's result is not a number" {
		t.Fatalf("a failure reads once in plain words: %q", r)
	}
	if strings.Contains(derefText(got["h1"].Text), "=") {
		t.Fatalf("a filter reads as words: %q", derefText(got["h1"].Text))
	}
	page, err := s.GetModelPage(context.Background(), gen.GetModelPageRequestObject{Id: "taxi_trips", Finder: gen.FinderNameIdeas})
	if err != nil {
		t.Fatal(err)
	}
	found := page.(gen.GetModelPage200JSONResponse).Found
	if found == nil || len(*found) == 0 || !strings.HasPrefix((*found)[0].Text, "2 ideas tested: 1 held and 1 repeated") {
		t.Fatalf("the page counts the checked list: %+v", found)
	}
}
