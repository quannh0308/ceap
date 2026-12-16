package api

import (
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/prove/readout"
)

func resolveReadoutWindow(p gen.GetProgramReadoutParams, now time.Time) (readout.Window, error) {
	var from, to string
	version := 0
	if p.From != nil {
		from = p.From.Format(time.DateOnly)
	}
	if p.To != nil {
		to = p.To.Format(time.DateOnly)
	}
	if p.Version != nil {
		version = *p.Version
	}
	w, err := readout.ResolveWindow(from, to, version, now)
	if err != nil {
		return w, &dataset.FieldError{Field: "window", Reason: "invalid_window: from must be on or before to, at most 365 days apart"}
	}
	return w, nil
}

func convertArm(a readout.ArmStats) gen.ArmStats {
	return gen.ArmStats{Outcomes: a.Outcomes, Successes: a.Successes, Rate: a.Rate}
}

func convertLoss(l readout.LossStats) gen.LossStats {
	return gen.LossStats{Payments: l.Payments, LossPer1000: l.LossPer1000, FrictionPer1000: l.FrictionPer1000}
}

func convertReadout(r readout.Readout) gen.Readout {
	out := gen.Readout{
		ProgramId: r.ProgramID, Metric: r.Metric, Status: gen.ReadoutStatus(r.Status),
		Window: gen.ReadoutWindow{From: r.Window.From, To: r.Window.To}, Kinds: []gen.KindStats{}, Budget: []gen.BudgetSpend{},
		Replayed: r.Replayed, ReplayAuc: r.ReplayAUC, OrganicFactor: r.OrganicFactor, Warnings: r.Warnings,
	}
	out.Arms.Treated, out.Arms.Holdout = convertArm(r.Arms["treated"]), convertArm(r.Arms["holdout"])
	if c, ok := r.Arms["challenger"]; ok {
		arm := convertArm(c)
		out.Arms.Challenger = &arm
	}
	out.HoldoutShare.Target, out.HoldoutShare.Actual = r.HoldoutShare.Target, r.HoldoutShare.Actual
	if r.Uplift != nil {
		out.Uplift = &gen.Uplift{Abs: r.Uplift.Abs, Ci95: r.Uplift.CI95[:]}
	}
	if a := r.Autofill; a != nil {
		out.Autofill = &gen.ReadoutAutofill{MaskedAccuracy: a.MaskedAccuracy, Checked: a.Checked, ExpectedCorrectRate: a.ExpectedCorrectRate}
	}
	if g := r.Enrich; g != nil {
		out.Enrich = &gen.ReadoutEnrich{MaskedAccuracy: g.MaskedAccuracy, Coverage: g.Coverage, Checked: g.Checked}
	}
	for _, k := range r.Kinds {
		out.Kinds = append(out.Kinds, gen.KindStats{Kind: k.Kind, Executed: k.Executed, SuccessRate: k.SuccessRate, AnswersPer1000: k.AnswersPer1000})
	}
	for _, b := range r.Budget {
		out.Budget = append(out.Budget, gen.BudgetSpend{Key: b.Key, Used: b.Used, Deferred: b.Deferred})
	}
	if f := r.Fraud; f != nil {
		out.Fraud = &gen.ReadoutFraud{Treated: convertLoss(f.Treated), Holdout: convertLoss(f.Holdout), Released: f.Released, Kept: f.Kept, TimedOut: f.TimedOut}
	}
	out.TimeToFix = convertTimeToFix(r.TimeToFix)
	out.Value, out.Delivery = convertValue(r.Value), convertDelivery(r.Delivery)
	if m := r.Model; m != nil {
		out.Model = &gen.ReadoutModel{
			ChampionVersion: m.Version, OfflineGainAtBudget: m.OfflineGainAtBudget, K: m.K, ModelValue: m.ModelValue, RuleValue: m.RuleValue,
			HoldoutGainAtBudget: m.HoldoutGainAtBudget, Replayed: m.Replayed, ReplayAuc: m.ReplayAUC,
		}
	}
	return out
}

func convertTimeToFix(f *readout.TimeToFix) *gen.ReadoutTimeToFix {
	if f == nil {
		return nil
	}
	convert := func(t readout.FixTime) gen.FixTime {
		return gen.FixTime{Closed: t.Closed, MedianHours: t.MedianHours, P90Hours: t.P90Hours}
	}
	return &gen.ReadoutTimeToFix{
		Treated: convert(f.Treated), Holdout: convert(f.Holdout),
		ClosedByFix: f.ByFix, ClosedByRoute: f.ByRoute, ClosedByNone: f.ByNone, Open: f.Open,
	}
}

func convertValue(v *readout.Value) *gen.ReadoutValue {
	if v == nil {
		return nil
	}
	return &gen.ReadoutValue{
		Treated: gen.ValueArm{Subjects: v.Treated.Subjects, Mean: v.Treated.Mean}, Holdout: gen.ValueArm{Subjects: v.Holdout.Subjects, Mean: v.Holdout.Mean},
		Diff: v.Diff, Ci95: v.CI95[:], WindowDays: v.WindowDays,
	}
}

func convertDelivery(d *readout.Delivery) *gen.ReadoutDelivery {
	if d == nil {
		return nil
	}
	return &gen.ReadoutDelivery{HandedOff: d.HandedOff, Sent: d.Sent, Skipped: d.Skipped, Failed: d.Failed, Unknown: d.Unknown, Pending: d.Pending, ReceiptDays: d.ReceiptDays}
}
