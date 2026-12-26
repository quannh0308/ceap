package modelrecipe_test

import (
	"strings"
	"testing"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
)

func TestThePageCheckFindsStockTextRawFormsAndAnUnflaggedLoss(t *testing.T) {
	run := mr.Run{Blocks: map[string]mr.BlockState{
		mr.BlockTrain:   {State: "carried"},
		mr.BlockJudge:   {State: mr.RunPassed, Sentence: "Off by 11% on rides a zone-hour."},
		mr.BlockFilter:  {State: mr.RunPassed, Sentence: "Kept 5 of 6; see map[a:1]."},
		mr.BlockMeasure: {State: mr.RunPassed, Sentence: "The picks were 10.7% faster.", Verdict: "lost"},
		mr.BlockSend:    {State: mr.RunFailed},
	}}
	hits := strings.Join(mr.CheckRun(run), "\n")
	for _, want := range []string{"train block passed with no result", "measure block lost to its baseline"} {
		if !strings.Contains(hits, want) {
			t.Errorf("missing %q in:\n%s", want, hits)
		}
	}
	if _, line := mr.Shown(run.Blocks[mr.BlockFilter], "units"); strings.Contains(line, "map[") || strings.Contains(hits, "filter") {
		t.Errorf("the page shows a raw map, or flags a line the read rule already words: %q\n%s", line, hits)
	}
	if strings.Contains(hits, "judge") || strings.Contains(hits, "send") {
		t.Errorf("a plain line or a failed block is not a hit:\n%s", hits)
	}
	run.Blocks[mr.BlockMeasure] = mr.BlockState{State: mr.RunPassed, Sentence: "The picks were 10.7% faster. This is worse than the baseline.", Verdict: "lost"}
	if strings.Contains(strings.Join(mr.CheckRun(run), "\n"), "measure block lost to its baseline") {
		t.Error("a loss that says so is not an unflagged loss")
	}
}

func TestThePageCheckFindsAChipThatSaysTheOppositeOfItsLine(t *testing.T) {
	run := mr.Run{Blocks: map[string]mr.BlockState{
		mr.BlockMeasure: {State: mr.RunPassed, Sentence: "The picks were 10.7% faster. This is worse than the baseline.", Verdict: mr.VerdictLost},
		mr.BlockJudge:   {State: mr.RunPassed, Sentence: "Its calibration error is 0.200 and must be at most 0.05: failed."},
		mr.BlockFilter:  {State: mr.RunPassed, Sentence: "Kept 5 of 9; 4 failed a trust check."},
	}}
	hits := strings.Join(mr.CheckRun(run), "\n")
	for b, line := range map[string]string{mr.BlockMeasure: run.Blocks[mr.BlockMeasure].Sentence, mr.BlockJudge: run.Blocks[mr.BlockJudge].Sentence} {
		chip := mr.Chip(mr.RunPassed, run.Blocks[b].Verdict)
		if (mr.ChipDisagrees(chip, line) != "") != strings.Contains(hits, "The "+b+" block's chip reads") {
			t.Errorf("the %s chip %q and CheckRun do not read the same fact:\n%s", b, chip, hits)
		}
	}
	if strings.Contains(hits, "filter block's chip") {
		t.Errorf("a filter that left rows out for a failed check did not fail:\n%s", hits)
	}
}

func TestThePageCheckFindsAFailureLeftRawAndAScoreThatReadNothing(t *testing.T) {
	run := mr.Run{State: mr.RunFailed, Error: "permanent: the select block does not run the  rule yet", Input: mr.FlowInput{ModelVersion: 2},
		Blocks: map[string]mr.BlockState{
			mr.BlockScore:  {State: mr.RunPassed, Sentence: "Read 0 order scores that model 2 wrote."},
			mr.BlockSelect: {State: mr.RunFailed, Sentence: "permanent: the select block does not run the  rule yet"},
		}}
	hits := strings.Join(mr.CheckRun(run), " ")
	for _, want := range []string{"read 0 rows from model 2", "blank where a name should be", "run failure"} {
		if !strings.Contains(hits, want) {
			t.Errorf("missing %q in %s", want, hits)
		}
	}
}

func TestThePageCheckFindsAStepThatCheckedNothingAddedRowsARepeatAndStockText(t *testing.T) {
	run := mr.Run{Blocks: map[string]mr.BlockState{
		mr.BlockMonitor:  {State: mr.RunPassed, In: 5, Out: 5, Sentence: "The champion stores no score reference yet, so drift is not read."},
		mr.BlockArm:      {State: mr.RunPassed, In: 140, Out: 280, Sentence: "Wrote the list: 140 treated and 140 held out."},
		mr.BlockMeasure:  {State: mr.RunPassed, Sentence: "Reached it 4 points more often than a pick of the same size of the same size."},
		mr.BlockFeatures: {State: mr.RunPassed, Sentence: "Features come from the default step of this purpose."},
		mr.BlockSend:     {State: mr.RunPassed, Sentence: "Practice: nothing was sent."},
		mr.BlockSelect:   {State: mr.RunPassed, In: 9, Out: 3, Sentence: "Picked 3 of 9 club members."},
	}}
	hits := strings.Join(mr.CheckRun(run), "\n")
	for _, want := range []string{"monitor block checked nothing", "arm block wrote 280 rows from the 140", "features block's line is stock text"} {
		if !strings.Contains(hits, want) {
			t.Errorf("missing %q in:\n%s", want, hits)
		}
	}
	if strings.Contains(hits, "send") || strings.Contains(hits, "select") || strings.Contains(hits, "measure") {
		t.Errorf("an empty result, a plain count or a phrase the wording layer says once is not a hit:\n%s", hits)
	}
	if !strings.Contains(strings.Join(mr.LineHits("measure", mr.RunPassed, 0, 0, "Reached it 4 points of the same size of the same size."), " "), "repeated phrase") {
		t.Error("a line said twice in a row is a hit before the wording layer reads it")
	}
	run.Blocks[mr.BlockArm] = mr.BlockState{State: mr.RunPassed, In: 140, Out: 280, Sentence: "Wrote the list: 140 treated, and added 140 held-out twins."}
	if strings.Contains(strings.Join(mr.CheckRun(run), "\n"), "arm") {
		t.Error("a line that names the added rows is not a hit")
	}
}

func TestAPageShowsAStepThatDidNothingAsSkippedAndNamesAddedRows(t *testing.T) {
	state, line := mr.Shown(mr.BlockState{State: mr.RunPassed, In: 5, Out: 5, Sentence: "No reference yet, so drift is not read."}, "members")
	if state != mr.RunSkipped || line == "" {
		t.Errorf("checked nothing: %s %q", state, line)
	}
	state, _ = mr.Shown(mr.BlockState{State: mr.RunPassed, Sentence: "Features come from the default step."}, "members")
	if state != mr.RunSkipped {
		t.Errorf("stock text with no rows: %s", state)
	}
	state, line = mr.Shown(mr.BlockState{State: mr.RunPassed, In: 3, Out: 6, Sentence: "Wrote 3 treated and 3 held out."}, "members")
	if state != mr.RunPassed || len(mr.LineHits("arm", state, 3, 6, line)) != 0 {
		t.Errorf("added rows: %s %q %v", state, line, mr.LineHits("arm", state, 3, 6, line))
	}
}
