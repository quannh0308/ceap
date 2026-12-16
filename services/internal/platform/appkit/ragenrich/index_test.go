package ragenrich

import (
	"context"
	"errors"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/quannh0308/ceap/services/internal/platform/app"
)

func TestChunkTextKeepsShortTextWhole(t *testing.T) {
	got := ChunkText("  White hanging heart  ", MaxPassageTokens, OverlapTokens)
	if len(got) != 1 || got[0].Text != "White hanging heart" || got[0].Offset != 2 {
		t.Fatalf("chunks %+v", got)
	}
	if ChunkText(" \n ", MaxPassageTokens, OverlapTokens) != nil {
		t.Fatal("blank text gave chunks")
	}
}

func TestChunkTextSplitsLongTextWithOverlap(t *testing.T) {
	words := make([]string, 1500)
	for i := range words {
		words[i] = "w" + strings.Repeat("x", i%7)
	}
	text := strings.Join(words, " ")
	got := ChunkText(text, MaxPassageTokens, OverlapTokens)
	if len(got) != 3 {
		t.Fatalf("%d chunks", len(got))
	}
	for _, c := range got {
		if n := len(strings.Fields(c.Text)); n > 600 || !strings.HasPrefix(text[c.Offset:], c.Text) {
			t.Fatalf("chunk at %d has %d words", c.Offset, n)
		}
	}
	if !strings.HasSuffix(text, got[2].Text) {
		t.Fatal("the last chunk does not end the text")
	}
}

func TestChunksCoverEveryWordAndStayUnderTheTokenCap(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		words := rapid.SliceOfN(rapid.StringMatching(`[a-z]{1,8}`), 0, 2000).Draw(t, "words")
		text := strings.Join(words, " ")
		chunks := ChunkText(text, MaxPassageTokens, OverlapTokens)
		covered := 0
		for _, c := range chunks {
			if EstimateTokens(c.Text) > MaxPassageTokens {
				t.Fatalf("chunk of %d tokens", EstimateTokens(c.Text))
			}
			end := c.Offset + len(c.Text)
			if end > covered && c.Offset <= covered+1 {
				covered = end
			}
		}
		if len(words) > 0 && covered != len(text) {
			t.Fatalf("covered %d of %d", covered, len(text))
		}
	})
}

func TestHashContentChangesWithTheModelAndTheText(t *testing.T) {
	a := HashContent("m1", "text")
	if a != HashContent("m1", " text ") || a == HashContent("m2", "text") || a == HashContent("m1", "other") || len(a) != 32 {
		t.Fatal("hash does not track model and text")
	}
}

func indexBatch(docs ...Document) IndexBatch {
	return IndexBatch{Index: "ceap-dev-catalog-fill", DatasetID: "retail_catalog", DatasetVersion: 2, Documents: docs}
}

func TestIndexingTwiceEmbedsOnlyChangedSources(t *testing.T) {
	w := newWorld()
	ctx := context.Background()
	first := indexBatch(Document{"85123A", "white hanging heart t-light holder"}, Document{"22142", "zinc lace box"}, Document{"blank", " "})
	reply, err := Act(ctx, w.deps(), buildRequest(KindIndex, first))
	if err != nil || reply.Status != app.StatusSent {
		t.Fatalf("reply %+v err %v", reply, err)
	}
	got := readResult[IndexResult](t, reply)
	if got.Indexed != 2 || got.Skipped != 1 || got.Passages != 2 || got.EmbeddingModel != "amazon.titan-embed-text-v2:0" || got.Tokens == 0 {
		t.Fatalf("first %+v", got)
	}
	second := indexBatch(Document{"85123A", "white hanging heart t-light holder"}, Document{"22142", "zinc lace box with lid"})
	reply, _ = Act(ctx, w.deps(), buildRequest(KindIndex, second))
	got = readResult[IndexResult](t, reply)
	if got.Indexed != 1 || got.Unchanged != 1 || w.embed.calls() != 3 {
		t.Fatalf("second %+v embeds %d", got, w.embed.calls())
	}
	state, ok, _ := w.sources.GetSource(ctx, "ceap-dev-catalog-fill", "22142")
	if !ok || state.EmbeddingModel != "amazon.titan-embed-text-v2:0" || state.DatasetVersion != 2 || state.Passages != 1 || state.IndexedAt.IsZero() {
		t.Fatalf("state %+v", state)
	}
	p := w.vectors.indexes["ceap-dev-catalog-fill"]["22142#0"]
	if p.Text != "zinc lace box with lid" || p.DatasetID != "retail_catalog" || p.SourceID != "22142" || p.Offset != 0 {
		t.Fatalf("passage %+v", p)
	}
}

func TestAShorterSourceDropsItsStalePassages(t *testing.T) {
	w := newWorld()
	ctx := context.Background()
	long := strings.Repeat("word ", 1000)
	_, _ = Act(ctx, w.deps(), buildRequest(KindIndex, indexBatch(Document{"doc", long})))
	if n := len(w.vectors.indexes["ceap-dev-catalog-fill"]); n != 2 {
		t.Fatalf("%d passages", n)
	}
	_, _ = Act(ctx, w.deps(), buildRequest(KindIndex, indexBatch(Document{"doc", "short now"})))
	idx := w.vectors.indexes["ceap-dev-catalog-fill"]
	if _, stale := idx["doc#1"]; stale || len(idx) != 1 || SourceOfKey("doc#1") != "doc" || SourceOfKey("plain") != "plain" {
		t.Fatalf("passages %v", idx)
	}
}

func TestIndexRefusesBadBatches(t *testing.T) {
	w := newWorld()
	many := make([]Document, MaxBatchDocs+1)
	for i := range many {
		many[i] = Document{SourceID: "s", Text: "t"}
	}
	cases := map[string]IndexBatch{
		"other stage": {Index: "ceap-prod-catalog-fill", DatasetID: "d", Documents: []Document{{"s", "t"}}},
		"no dataset":  {Index: "ceap-dev-catalog-fill", Documents: []Document{{"s", "t"}}},
		"no source":   {Index: "ceap-dev-catalog-fill", DatasetID: "d", Documents: []Document{{"", "t"}}},
		"too many":    {Index: "ceap-dev-catalog-fill", DatasetID: "d", Documents: many},
	}
	for name, b := range cases {
		reply, err := Act(context.Background(), w.deps(), buildRequest(KindIndex, b))
		if err != nil || reply.Status != app.StatusFailed {
			t.Errorf("%s: reply %+v err %v", name, reply, err)
		}
	}
	reply, _ := Act(context.Background(), w.deps(), app.ChannelRequest{Kind: KindIndex, Gap: map[string]any{"documents": "x"}})
	if reply.Status != app.StatusFailed {
		t.Fatalf("undecodable batch %+v", reply)
	}
}

func TestIndexErrorsAreReturnedForARetry(t *testing.T) {
	ctx := context.Background()
	w := newWorld()
	w.embed.err = errBoom
	if _, err := Act(ctx, w.deps(), buildRequest(KindIndex, indexBatch(Document{"a", "text"}))); !errors.Is(err, errBoom) {
		t.Fatalf("embed err %v", err)
	}
	w = newWorld()
	w.vectors.err = errBoom
	if _, err := Act(ctx, w.deps(), buildRequest(KindIndex, indexBatch(Document{"a", "text"}))); !errors.Is(err, errBoom) {
		t.Fatalf("index err %v", err)
	}
	w = newWorld()
	w.sources.err = errBoom
	if _, err := Act(ctx, w.deps(), buildRequest(KindIndex, indexBatch(Document{"a", "text"}))); !errors.Is(err, errBoom) {
		t.Fatalf("state err %v", err)
	}
}

func TestPurgeDeletesOnlyThisStagesIndexes(t *testing.T) {
	w := newWorld()
	w.vectors.indexes["ceap-dev-a"] = map[string]Passage{}
	w.vectors.indexes["ceap-dev-b"] = map[string]Passage{}
	w.vectors.indexes["ceap-prod-a"] = map[string]Passage{}
	reply, err := Act(context.Background(), w.deps(), app.ChannelRequest{Kind: KindPurge})
	if err != nil || readResult[map[string]int](t, reply)["deletedIndexes"] != 2 || len(w.vectors.indexes) != 1 {
		t.Fatalf("reply %+v err %v left %v", reply, err, w.vectors.indexes)
	}
	w.vectors.err = errBoom
	if _, err := Act(context.Background(), w.deps(), app.ChannelRequest{Kind: KindPurge}); !errors.Is(err, errBoom) {
		t.Fatalf("purge err %v", err)
	}
	if reply, _ := Act(context.Background(), w.deps(), app.ChannelRequest{Kind: "ask"}); reply.Status != app.StatusFailed {
		t.Fatalf("unknown kind %+v", reply)
	}
}

func TestCostUSDUsesThePriceOfEachModel(t *testing.T) {
	if got := CostUSD("amazon.nova-lite-v1:0", 1000, 1000); got != 0.0003 {
		t.Fatalf("nova %v", got)
	}
	if got := CostUSD("amazon.titan-embed-text-v2:0", 50000, 0); got != 0.001 {
		t.Fatalf("titan %v", got)
	}
	if CostUSD("unknown", 1000, 1000) != 0 {
		t.Fatal("unknown model has a price")
	}
}
