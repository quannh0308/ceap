package modelrecipe

import (
	"strings"
	"testing"
)

func TestWordsSayEachBlockInOneSentence(t *testing.T) {
	got := Words(loadRecipe(t, "nyc-yellow-busy-zone-hours"))
	var all []string
	for _, s := range got {
		if strings.Count(s.Sentence, ". ") > 1 {
			t.Errorf("%s: %q", s.Block, s.Sentence)
		}
		all = append(all, s.Sentence)
	}
	text := strings.Join(all, " ")
	for _, want := range []string{"forecasts rides and speed", "up to 10 of the busiest", "held twin", "after you approve each run", "rides expected, not people reached", "only when you start it"} {
		if !strings.Contains(text, want) {
			t.Errorf("words miss %q: %s", want, text)
		}
	}
	retail := strings.Join(sentences(Words(loadRecipe(t, "retail-repeat-buyers"))), " ")
	for _, want := range []string{"500 most likely", "holds out 20%", "sends nothing", "order again within 90 days"} {
		if !strings.Contains(retail, want) {
			t.Errorf("retail words miss %q: %s", want, retail)
		}
	}
	if SourceWords(SourceCode) != "Your code" || VersionRecordWords != "how this version was made" {
		t.Fatal("source words")
	}
}

func sentences(b []BlockSentence) []string {
	out := make([]string, len(b))
	for i, s := range b {
		out[i] = s.Sentence
	}
	return out
}

func TestAJudgeWithNoBarOfItsOwnSaysThePurposeBar(t *testing.T) {
	r := loadRecipe(t, "retail-repeat-buyers")
	if got := blockWords(r, BlockJudge); !strings.Contains(got, "calibration error is at most 0.05") {
		t.Errorf("classify judge with no bar: %q", got)
	}
	if got := blockWords(setBlock(r, BlockJudge, `{"bar":"auc >= 0.7"}`), BlockJudge); got != "" {
		t.Errorf("a judge with its own bar reads it from its settings: %q", got)
	}
}

func TestBlockWordsForEveryRule(t *testing.T) {
	r := loadRecipe(t, "retail-repeat-buyers")
	th := 0.4
	for rule, want := range map[string]string{SelectTopNPerGroup: "in each hour", SelectAtLeast: "at least 0.40", SelectAtMost: "at most", SelectSegmentIn: "groups a, b", SelectProgram: "program's own rules"} {
		s := setBlock(r, BlockSelect, `{}`)
		b := defaultBlock(SelectSettings{Rule: rule, N: 3, Group: "hour", Threshold: &th, Segments: []string{"a", "b"}})
		s.Blocks[BlockSelect] = b
		if got := blockWords(s, BlockSelect); !strings.Contains(got, want) {
			t.Errorf("%s: %q", rule, got)
		}
	}
	f := setBlock(r, BlockFilter, `{"cooldownDays":30,"rules":[{"name":"uk","rule":"country = 'UK'"}]}`)
	if got := blockWords(f, BlockFilter); !strings.Contains(got, "last 30 days") || !strings.Contains(got, "rows that fail the rule country is UK") {
		t.Errorf("filter: %q", got)
	}
	h := setBlock(r, BlockSend, `{"kind":"handoff"}`)
	if got := blockWords(h, BlockSend); !strings.Contains(got, "campaign tool once") {
		t.Errorf("handoff: %q", got)
	}
	code := withBlock(r, BlockSelect, Block{Source: SourceCode, Version: 1, App: &AppRef{App: "my-select"}})
	if got := blockWords(code, BlockSelect); got != "The select step runs your app my-select." {
		t.Errorf("code: %q", got)
	}
	for in, want := range map[string]string{"weekly MON 03:00": "every week on MON 03:00 UTC", "daily 02:00": "every day at 02:00 UTC", "on_new_version": "each new version", "cron(0 2 * * ? *)": "program's schedule"} {
		if got := scheduleWords(in); !strings.Contains(got, want) {
			t.Errorf("%s: %q", in, got)
		}
	}
	prog := r
	prog.Arms = Arms{Kind: ArmsProgram, Holdout: 0.1}
	if !strings.Contains(armWords(prog), "program's arms") {
		t.Error(armWords(prog))
	}
	seg := Recipe{Purpose: PurposeSegment, Blocks: map[string]Block{BlockTarget: {}}}
	if !strings.Contains(targetWords(seg), "groups") || !strings.Contains(targetWords(Recipe{Purpose: PurposeRank}), "ranks") {
		t.Error("target words")
	}
	pop := setBlock(r, BlockData, `{"population":"country = 'UK'"}`)
	if !strings.Contains(dataWords(pop), "keeps rows") {
		t.Error(dataWords(pop))
	}
}
