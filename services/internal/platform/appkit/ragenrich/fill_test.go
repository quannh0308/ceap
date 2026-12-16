package ragenrich

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/quannh0308/ceap/services/internal/platform/app"
)

func seedCatalog(t *testing.T, w *world) {
	t.Helper()
	batch := indexBatch(
		Document{"85123A", "Item 85123A: white hanging heart t-light holder, sold in packs of 32."},
		Document{"22142", "Item 22142: zinc lace box, a small storage box."},
		Document{"20266", "Item 20266: ivory wood bag for gifts."},
	)
	if _, err := Act(context.Background(), w.deps(), buildRequest(KindIndex, batch)); err != nil {
		t.Fatal(err)
	}
}

func fillRequest() FillRequest {
	return FillRequest{
		Index: "ceap-dev-catalog-fill", Subject: "85123A", Field: "description", MinConfidence: 0.8,
		Record: map[string]string{"stock_code": "85123A", "price": "2.55", "description": ""},
	}
}

func TestAGroundedFillCarriesItsCitationsTokensAndCost(t *testing.T) {
	w := newWorld()
	seedCatalog(t, w)
	w.model.reply = "```json\n{\"value\": \"WHITE HANGING HEART T-LIGHT HOLDER\", \"citations\": [\"p1\"], \"confidence\": 0.95}\n```"
	reply, err := Act(context.Background(), w.deps(), buildRequest(KindEnrich, fillRequest()))
	if err != nil || reply.Status != app.StatusFilled {
		t.Fatalf("reply %+v err %v", reply, err)
	}
	got := readResult[FillResult](t, reply)
	if got.Value == nil || *got.Value != "WHITE HANGING HEART T-LIGHT HOLDER" || got.Confidence != 0.95 || got.NoFill != "" {
		t.Fatalf("fill %+v", got)
	}
	if len(got.Citations) != 1 || got.Citations[0].SourceID != "85123A" || got.Citations[0].DatasetID != "retail_catalog" {
		t.Fatalf("citations %+v", got.Citations)
	}
	if got.Retrieved != 1 || got.TokensIn != 1000 || got.TokensOut != 40 || got.CostUSD <= 0 {
		t.Fatalf("usage %+v", got)
	}
	if len(w.model.systems) != 1 || !strings.Contains(w.model.systems[0], `leave out labels such as "Product name:"`) {
		t.Fatalf("system text %v", w.model.systems)
	}
	if !strings.Contains(w.model.prompts[0], `"id":"p1"`) || !strings.Contains(w.embed.texts[len(w.embed.texts)-1], "description of 85123A\nprice: 2.55") {
		t.Fatalf("prompt %s query %v", w.model.prompts[0], w.embed.texts)
	}
}

func TestEveryFailedAnswerIsANoFillWithItsReason(t *testing.T) {
	cases := map[string]string{
		"not json":       "I think it is a heart",
		"broken json":    "{\"value\": ",
		"null value":     `{"value": null, "citations": [], "confidence": 0}`,
		"no citation":    `{"value": "X", "citations": [], "confidence": 0.9}`,
		"made-up id":     `{"value": "X", "citations": ["p2"], "confidence": 0.9}`,
		"not an id":      `{"value": "X", "citations": ["source-1"], "confidence": 0.9}`,
		"low confidence": `{"value": "X", "citations": ["p1"], "confidence": 0.5}`,
	}
	want := map[string]string{
		"not json": NoFillBadReply, "broken json": NoFillBadReply, "null value": NoFillNoAnswer, "no citation": NoFillUngrounded,
		"made-up id": NoFillUngrounded, "not an id": NoFillUngrounded, "low confidence": NoFillLow,
	}
	for name, text := range cases {
		w := newWorld()
		seedCatalog(t, w)
		w.model.reply = text
		reply, err := Act(context.Background(), w.deps(), buildRequest(KindEnrich, fillRequest()))
		got := readResult[FillResult](t, reply)
		if err != nil || reply.Status != app.StatusFilled || got.Value != nil || got.NoFill != want[name] {
			t.Errorf("%s: %+v err %v", name, got, err)
		}
	}
}

func TestNoPassagesMeansNoModelCall(t *testing.T) {
	w := newWorld()
	reply, err := Act(context.Background(), w.deps(), buildRequest(KindEnrich, fillRequest()))
	got := readResult[FillResult](t, reply)
	if err != nil || got.NoFill != NoFillNoPassages || len(w.model.prompts) != 0 || got.CostUSD <= 0 {
		t.Fatalf("fill %+v err %v prompts %d", got, err, len(w.model.prompts))
	}
}

func TestRetrievalIsScopedToTheSubjectAndKeepsTheExclude(t *testing.T) {
	w := newWorld()
	seedCatalog(t, w)
	w.model.reply = `{"value": null}`
	req := fillRequest()
	req.Exclude, req.TopK = &Exclude{DatasetID: "online_retail", SourceID: "85123A"}, 50
	_, _ = Act(context.Background(), w.deps(), buildRequest(KindEnrich, req))
	want := Scope{SourceID: "85123A", Exclude: req.Exclude}
	if len(w.vectors.queried) != 1 || w.vectors.queried[0].SourceID != want.SourceID || *w.vectors.queried[0].Exclude != *want.Exclude {
		t.Fatalf("queried %+v", w.vectors.queried)
	}
	if !strings.Contains(w.model.prompts[0], "85123A: white") || strings.Contains(w.model.prompts[0], "22142") {
		t.Fatalf("prompt %s", w.model.prompts[0])
	}
	if pickTopK(50, 3) != MaxTopK || pickTopK(0, 3) != 3 || pickTopK(0, 0) != DefaultTopK {
		t.Fatal("top k")
	}
}

func TestTheMaskedSubjectsOwnPassageIsNeverRetrieved(t *testing.T) {
	w := newWorld()
	seedCatalog(t, w)
	req := fillRequest()
	req.Exclude = &Exclude{DatasetID: "retail_catalog", SourceID: "85123A"}
	reply, err := Act(context.Background(), w.deps(), buildRequest(KindEnrich, req))
	got := readResult[FillResult](t, reply)
	if err != nil || got.NoFill != NoFillNoPassages || len(w.model.prompts) != 0 {
		t.Fatalf("fill %+v err %v", got, err)
	}
}

func TestACitationOfAnotherSubjectIsUngrounded(t *testing.T) {
	passages := []Passage{{Key: "a", SourceID: "20000", Text: "red lantern"}, {Key: "b", SourceID: "20091", Text: "black clock"}}
	var res FillResult
	JudgeAnswer(`{"value":"Black Vintage Clock","citations":["p2"],"confidence":0.9}`, "20000", passages, 0.8, &res)
	if res.Value != nil || res.NoFill != NoFillUngrounded {
		t.Fatalf("fill %+v", res)
	}
	res = FillResult{}
	JudgeAnswer(`{"value":"Red Lantern","citations":["p1"],"confidence":0.9}`, "20000", passages, 0.8, &res)
	if res.Value == nil || *res.Value != "Red Lantern" {
		t.Fatalf("fill %+v", res)
	}
}

func TestFillRefusesBadRequestsAndReturnsServiceErrors(t *testing.T) {
	w := newWorld()
	req := fillRequest()
	req.Index = "ceap-prod-x"
	if reply, _ := Act(context.Background(), w.deps(), buildRequest(KindEnrich, req)); reply.Status != app.StatusFailed {
		t.Fatalf("other stage %+v", reply)
	}
	if reply, _ := Act(context.Background(), w.deps(), app.ChannelRequest{Kind: KindEnrich, Gap: map[string]any{"record": 1}}); reply.Status != app.StatusFailed {
		t.Fatalf("bad gap %+v", reply)
	}
	w.embed.err = errBoom
	if _, err := Act(context.Background(), w.deps(), buildRequest(KindEnrich, fillRequest())); !errors.Is(err, errBoom) {
		t.Fatalf("embed %v", err)
	}
	w = newWorld()
	seedCatalog(t, w)
	w.model.err = errBoom
	if _, err := Act(context.Background(), w.deps(), buildRequest(KindEnrich, fillRequest())); !errors.Is(err, errBoom) {
		t.Fatalf("model %v", err)
	}
	w.vectors.err = errBoom
	if _, err := Act(context.Background(), w.deps(), buildRequest(KindEnrich, fillRequest())); !errors.Is(err, errBoom) {
		t.Fatalf("vectors %v", err)
	}
}

func TestEveryCitationIsARetrievedPassage(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(1, 8).Draw(t, "passages")
		passages := make([]Passage, n)
		for i := range passages {
			passages[i] = Passage{Key: PassageKey(fmt.Sprint(i), 0), SourceID: fmt.Sprint(i), Text: "t"}
		}
		ids := rapid.SliceOfN(rapid.StringMatching(`p[0-9]{1,2}|q1|p01`), 0, 5).Draw(t, "ids")
		confidence := rapid.Float64Range(-1, 2).Draw(t, "confidence")
		text := fmt.Sprintf(`{"value":"v","citations":[%s],"confidence":%g}`, quoteAll(ids), confidence)
		var res FillResult
		subject := fmt.Sprint(rapid.IntRange(0, n).Draw(t, "subject"))
		JudgeAnswer(text, subject, passages, 0.8, &res)
		for _, c := range res.Citations {
			if !slices.ContainsFunc(passages, func(p Passage) bool { return p.SourceID == c.SourceID }) || c.SourceID != subject {
				t.Fatalf("citation %+v is not a retrieved passage of %s", c, subject)
			}
		}
		if res.Value != nil && (len(res.Citations) == 0 || res.Confidence < 0.8) {
			t.Fatalf("a fill without grounding or below the threshold: %+v", res)
		}
	})
}

func quoteAll(ids []string) string {
	q := make([]string, len(ids))
	for i, id := range ids {
		q[i] = `"` + id + `"`
	}
	return strings.Join(q, ",")
}
