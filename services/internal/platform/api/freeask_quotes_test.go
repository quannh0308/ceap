package api

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/understand/askceap"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

type oneBrief struct{ b gen.WrittenBrief }

func (o oneBrief) ReadWrittenBrief(context.Context, string) (gen.WrittenBrief, bool, error) {
	return o.b, true, nil
}

func testBrief() gen.WrittenBrief {
	recipe, outside := "/data/nyc_yellow/recipes/busy", "https://example.com/x"
	return gen.WrittenBrief{Main: gen.BriefMain{Table: "nyc_yellow", Version: 2},
		Analysed: gen.BriefAnalysed{Text: "It reads this as city taxi trips in New York, and you as the operator."},
		Learnt: []gen.BriefItem{{Text: "The forecast is off by 11.2% a zone-hour.", Strength: "model_checked", Link: &recipe},
			{Text: "Taxi fleets tip 15% in most cities.", Strength: "industry_source", Link: &outside}},
		Built: gen.BriefBuilt{Text: "Built 12 data tables."}}
}

func TestTheBriefsLinesArePassagesWithCEAPPageLinksAndOnlyCheckedNumbers(t *testing.T) {
	b := testBrief()
	got := BriefPassages("nyc_yellow", &b)
	ids := []string{}
	for _, p := range got {
		ids = append(ids, fmt.Sprintf("%s %s %t", p.ID, p.Link, p.Checked))
	}
	want := "b-analysed /data/nyc_yellow/brief true|b-learnt-1 /data/nyc_yellow/recipes/busy true|b-learnt-2 /data/nyc_yellow/brief false|b-built /data/nyc_yellow/brief true"
	if strings.Join(ids, "|") != want {
		t.Fatalf("got %s", strings.Join(ids, "|"))
	}
	b.Stale = true
	if BriefPassages("nyc_yellow", &b)[0].Checked {
		t.Fatal("a stale brief line lends its numbers")
	}
	s := &Server{deps: Deps{Writeup: WriteupDeps{Briefs: oneBrief{b: testBrief()}}}}
	if got, _ := s.briefReader(home.Family{ID: "nyc_yellow"}, []string{"taxi_zones"})(context.Background()); got != nil {
		t.Fatalf("a caller who may not read the main table got the brief: %+v", got)
	}
}

func TestAQuoteThatIsNotInItsSourceIsACEAPQualityIssueAndTheLogKeepsTheNewest(t *testing.T) {
	blobs := &memBlobs{items: map[string][]byte{}}
	s := &Server{deps: Deps{Home: HomeDeps{Blobs: blobs}, Now: time.Now, Writeup: WriteupDeps{Briefs: oneBrief{b: testBrief()}}}}
	st := freeAskStore{blobs: blobs, now: time.Now}
	good := askceap.QuoteRecord{AskID: "a1", Question: "which city is this?", Sources: []askceap.Quoted{{Kind: askceap.SourceBrief, Quote: "city taxi trips in New York"}},
		SourceIDs: []string{"b-analysed"}, SourceTexts: []string{"It reads this as city taxi trips in New York."}}
	bad := good
	bad.AskID, bad.Sources = "a2", []askceap.Quoted{{Kind: askceap.SourceBrief, Quote: "yellow cabs of New York City"}}
	bad.Refused = "the quote is not in passage b-analysed"
	for i := range quoteKeep + 3 {
		r := good
		r.AskID = fmt.Sprintf("g%d", i)
		if err := st.SaveQuoted(context.Background(), "nyc_yellow", &r); err != nil {
			t.Fatal(err)
		}
	}
	_ = st.SaveQuoted(context.Background(), "nyc_yellow", &bad)
	issues := s.askQuoteIssues(context.Background(), home.Family{ID: "nyc_yellow"})
	if len(issues) != 1 || issues[0].FixBy != "ceap" || issues[0].Id != "ask-quote-a2" || !strings.Contains(issues[0].Label, "yellow cabs of New York City") {
		t.Fatalf("issues %+v", issues)
	}
	var log []askceap.QuoteRecord
	_, _ = st.read(context.Background(), quotePrefix+"nyc_yellow", quoteKey, &log)
	if len(log) != quoteKeep || log[len(log)-1].AskID != "a2" {
		t.Fatalf("log keeps %d", len(log))
	}
}
