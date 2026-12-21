package modelrecipe

import (
	"github.com/quannh0308/ceap/services/internal/act/chooser"
	"github.com/quannh0308/ceap/services/internal/act/program"
)

func FromProgram(s program.Spec) Recipe {
	purpose, unit := PurposeRank, unitOf([]string{s.Subject})
	if isPairProgram(s) {
		purpose, unit = PurposeForecast, UnitZoneHour
	}
	r := baseRecipe(s.Program, s.Dataset, s.Dataset, purpose, unit, []string{s.Subject})
	r.RecipeID, r.Title = s.Program, s.Title
	r.Arms = Arms{Kind: ArmsProgram, Holdout: s.Holdout, Program: s.Program}
	r.Approve, r.Remedy = ApproveAcceptedVersion, ""
	if s.Approve == program.ApproveModes[1] {
		r.Approve = ApproveEveryRun
	}
	r.Blocks[BlockData] = defaultBlock(DataSettings{Joins: s.Joins, Gaps: s.Gaps, Subject: s.Subject})
	r.Blocks[BlockFilter] = defaultBlock(FilterSettings{Exclude: s.Eligibility.Exclude, CooldownDays: s.Eligibility.CooldownDays})
	r.Blocks[BlockSelect] = defaultBlock(SelectSettings{Rule: SelectProgram, Choose: s.Choose, Priority: s.Arbitration.Priority, Budget: s.Arbitration.Budget})
	r.Blocks[BlockSend] = defaultBlock(SendSettings{Actions: actionsToMaps(s.Actions), FirstRun: s.Approve == program.ApproveModes[0]})
	r.Blocks[BlockMeasure] = defaultBlock(MeasureSettings{Success: s.Success, Outcome: s.Outcome, Receipts: s.Receipts})
	r.Blocks[BlockScore] = defaultBlock(ScoreSettings{Schedule: s.Schedule})
	if s.Rank != nil {
		rankBlocks(&r, *s.Rank, s.Schedule)
	}
	return r
}

func rankBlocks(r *Recipe, k program.Rank, schedule string) {
	r.Blocks[BlockFeatures] = defaultBlock(FeatureSettings{SQL: k.Features})
	r.Blocks[BlockTarget] = defaultBlock(TargetSettings{Column: k.Label})
	r.Blocks[BlockTrain] = defaultBlock(TrainSettings{Schedule: "cron(0 3 ? * MON *)", Model: k.Model})
	r.Blocks[BlockJudge] = defaultBlock(JudgeSettings{MinGainAtBudget: k.MinGainAtBudget})
	r.Blocks[BlockScore] = defaultBlock(ScoreSettings{Schedule: schedule, Serving: k.Serving})
	sel, _ := Settings[SelectSettings](r.Blocks[BlockSelect])
	sel.BudgetPerDay = k.BudgetPerDay
	r.Blocks[BlockSelect] = defaultBlock(sel)
}

func isPairProgram(s program.Spec) bool {
	return s.Holdout == 0.5 && s.Approve == program.ApproveModes[1] && len(s.Actions) == 1 && s.Actions[0].Kind == "guidance"
}

func CompileProgram(r Recipe) program.Spec {
	d, _ := Settings[DataSettings](r.Block(BlockData))
	f, _ := Settings[FilterSettings](r.Block(BlockFilter))
	sel, _ := Settings[SelectSettings](r.Block(BlockSelect))
	send, _ := Settings[SendSettings](r.Block(BlockSend))
	m, _ := Settings[MeasureSettings](r.Block(BlockMeasure))
	score, _ := Settings[ScoreSettings](r.Block(BlockScore))
	actions, _ := mapsToActions(send.Actions)
	s := program.Spec{Program: r.programID(), Title: r.Title, Dataset: r.Family, Joins: d.Joins, Gaps: d.Gaps, Subject: firstOr(d.Subject, r.Unit.Key),
		Eligibility: program.Eligibility{Exclude: f.Exclude, CooldownDays: f.CooldownDays}, Actions: actions,
		Choose: sel.Choose, Arbitration: program.Arbitration{Priority: sel.Priority, Budget: sel.Budget}, Holdout: r.Arms.Holdout,
		Success: m.Success, Schedule: score.Schedule, Approve: programApprove(r.Approve, send.FirstRun), Receipts: m.Receipts, Outcome: m.Outcome}
	if r.Purpose == PurposeRank {
		s.Rank = compileRank(r, sel, score)
	}
	return s
}

func compileRank(r Recipe, sel SelectSettings, score ScoreSettings) *program.Rank {
	f, _ := Settings[FeatureSettings](r.Block(BlockFeatures))
	t, _ := Settings[TargetSettings](r.Block(BlockTarget))
	tr, _ := Settings[TrainSettings](r.Block(BlockTrain))
	j, _ := Settings[JudgeSettings](r.Block(BlockJudge))
	if tr.Model == "" && f.SQL == "" && t.Column == "" {
		return nil
	}
	return &program.Rank{Model: tr.Model, Label: t.Column, Features: f.SQL, MinGainAtBudget: j.MinGainAtBudget, BudgetPerDay: sel.BudgetPerDay, Serving: score.Serving}
}

func (r Recipe) programID() string {
	if r.Arms.Program != "" {
		return r.Arms.Program
	}
	return r.RecipeID
}

func programApprove(mode string, firstRun bool) string {
	switch {
	case mode == ApproveEveryRun:
		return program.ApproveModes[1]
	case firstRun:
		return program.ApproveModes[0]
	}
	return ""
}

func firstOr(s string, key []string) string {
	if s != "" || len(key) == 0 {
		return s
	}
	return key[0]
}

func AssignProgramArm(r Recipe, unitKey string) chooser.Arm {
	return chooser.AssignArm(r.programID(), unitKey, r.Arms.Holdout)
}
