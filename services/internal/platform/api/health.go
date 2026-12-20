package api

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/models/brain"
	"github.com/quannh0308/ceap/services/internal/models/health"
	"github.com/quannh0308/ceap/services/internal/models/remedy"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/prove/pin"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

const (
	MonitorRunsPerDay = 2
	MonitorMonthlyUSD = 5.0
	monitorJobLabel   = "monitor"
)

// HealthStore reads model health and keeps the monitor gate's counters.
type HealthStore interface {
	health.Store
	MarkReady(ctx context.Context, family, readyAt string) error
	LastReady(ctx context.Context, family string) (string, error)
	MonthCost(ctx context.Context, family string, at time.Time) (float64, error)
	ReserveRun(ctx context.Context, family string, at time.Time, maxRuns int) (bool, error)
	PutSkip(ctx context.Context, family, reason string, at time.Time) error
}

type HealthDeps struct {
	Store      HealthStore
	Remedy     remedy.Store
	MonitorJob string
}

// MonitorGateEvent is what the gate state machine sends: mark when the load arrives, start after the quiet time.
type MonitorGateEvent struct {
	Dataset string `json:"dataset"`
	Version int    `json:"version"`
	ReadyAt string `json:"readyAt"`
	Phase   string `json:"phase"`
}

func labelOf(feature string) string { return health.LabelOf(feature) }

func splitRef(ref string) (outcome, family string) {
	outcome, family, _ = strings.Cut(ref, "@")
	return outcome, family
}

func (s *Server) readHealth(ctx context.Context, ref string) ([]health.Record, error) {
	if s.deps.Health.Store == nil {
		return nil, nil
	}
	return s.deps.Health.Store.ListHealth(ctx, ref)
}

// healthLine is the portfolio health of one model; failed label checks keep their attention line.
func (s *Server) healthLine(ctx context.Context, ref string, keep gen.ModelHealthLine) gen.ModelHealthLine {
	records, err := s.readHealth(ctx, ref)
	if err != nil {
		slog.WarnContext(ctx, "model health read failed", "ref", ref, "error", err)
		return keep
	}
	link := "/models/" + ref + "/health"
	l := health.LineOf(records)
	if keep.State == health.Attention && l.State != health.Attention {
		return gen.ModelHealthLine{State: keep.State, Reason: keep.Reason, Link: &link, Next: s.nextStep(ctx, ref)}
	}
	out := gen.ModelHealthLine{State: l.State, Reason: l.Reason, Link: &link}
	if l.DataVersion > 0 {
		out.DataVersion = &l.DataVersion
	}
	out.Next = s.nextStep(ctx, ref)
	return out
}

// nextStep is the remedy ladder's next step for the portfolio row; a read failure leaves it out.
func (s *Server) nextStep(ctx context.Context, ref string) *string {
	v, err := s.remedyView(ctx, ref)
	if err != nil {
		slog.WarnContext(ctx, "remedy read failed", "ref", ref, "error", err)
		return nil
	}
	return &v.Next
}

func (s *Server) GetModelHealth(ctx context.Context, req gen.GetModelHealthRequestObject) (gen.GetModelHealthResponseObject, error) {
	records, err := s.readHealth(ctx, req.Name)
	if err != nil {
		return nil, err
	}
	outcome, family := splitRef(req.Name)
	out := gen.ModelHealth{Ref: req.Name, Name: outcome, Steps: []gen.StepCard{}, Features: []gen.HealthFeature{}, Skew: []gen.HealthSkew{}, Points: []gen.ShadowPoint{}, Series: []gen.HealthPoint{}}
	m, err := s.findModel(ctx, family, outcome)
	if err != nil {
		return nil, err
	}
	if family != "" {
		out.Family = &family
	}
	r := health.Newest(records)
	loop, err := s.loopTwo(ctx, req.Name, r, m)
	if err != nil {
		return nil, err
	}
	fillLoop(&out, loop, r, m)
	if r == nil {
		out.State, out.Reason, out.Verdict = health.NotMonitored, health.NotYet, health.NotYet
		if loop.attention != "" {
			out.State, out.Reason, out.Verdict = health.Attention, loop.attention, loop.attention
		}
		return gen.GetModelHealth200JSONResponse(out), nil
	}
	w := s.pinWriter(home.Family{ID: family})
	if err := s.fillHealth(ctx, w, &out, r, m); err != nil {
		return nil, err
	}
	out.Series = convertSeries(records)
	if family != "" && s.deps.Health.Store != nil {
		if skip, err := s.deps.Health.Store.ReadSkip(ctx, family); err == nil && skip != "" {
			out.Skipped = &skip
		}
	}
	return gen.GetModelHealth200JSONResponse(out), nil
}

func (s *Server) GetModelDrift(ctx context.Context, req gen.GetModelDriftRequestObject) (gen.GetModelDriftResponseObject, error) {
	records, err := s.readHealth(ctx, req.Name)
	if err != nil {
		return nil, err
	}
	r := health.Newest(records)
	if r == nil {
		return nil, fmt.Errorf("model health of %s: %w", req.Name, dataset.ErrNotFound)
	}
	outcome, family := splitRef(req.Name)
	m, err := s.findModel(ctx, family, outcome)
	if err != nil {
		return nil, err
	}
	features, err := s.pinFeatures(ctx, s.pinWriter(home.Family{ID: family}), r, m)
	if err != nil {
		return nil, err
	}
	return gen.GetModelDrift200JSONResponse(gen.ModelDrift{Ref: req.Name, DataVersion: &r.DataVersion, Features: features}), nil
}

func (s *Server) findModel(ctx context.Context, family, outcome string) (*brain.Model, error) {
	if family == "" || s.deps.Home.Blobs == nil {
		return nil, nil
	}
	st, _, err := brain.ReadState(ctx, s.deps.Home.Blobs, family)
	if err != nil {
		return nil, err
	}
	for i := range st.Models {
		if st.Models[i].Name == outcome {
			return &st.Models[i], nil
		}
	}
	return nil, nil
}

func healthReads(r *health.Record) []pin.Read {
	out := make([]pin.Read, 0, len(r.Versions))
	for d, v := range r.Versions {
		out = append(out, pin.Read{Dataset: d, Version: v})
	}
	slices.SortFunc(out, func(a, b pin.Read) int { return strings.Compare(a.Dataset, b.Dataset) })
	return out
}

func (s *Server) pinHealth(ctx context.Context, w *pin.Writer, r *health.Record, label, output, unit string, value float64) (string, error) {
	params := map[string]string{"ref": r.Ref, "dataVersion": strconv.Itoa(r.DataVersion), "unit": unit}
	if r.ReferenceDataVersion > 0 {
		params["referenceDataVersion"] = strconv.Itoa(r.ReferenceDataVersion)
	}
	if r.Replay != "" {
		params["replay"] = r.Replay
	}
	if r.At != "" {
		params["runStarted"] = r.At
	}
	p, err := w.Job(ctx, label, monitorJobLabel, cmpText(r.RunID == "", "weekly check "+r.Day, r.RunID), output, healthReads(r), params, value)
	return p.ID, err
}

func (s *Server) fillHealth(ctx context.Context, w *pin.Writer, out *gen.ModelHealth, r *health.Record, m *brain.Model) error {
	out.State, out.Reason, out.Verdict = r.State, health.Words(r.Reason), health.Verdict(r)
	out.DataVersion, out.Replay, out.CheckedAt = &r.DataVersion, optional(health.ReplayWords(r.Replay)), optional(r.At)
	out.Decider, out.TooFew = optional(r.Decider), &r.Drift.TooFew
	if r.ModelVersion > 0 {
		out.ModelVersion, out.ReferenceDataVersion = &r.ModelVersion, &r.ReferenceDataVersion
	}
	out.ReferenceReplay, out.ReferenceBuiltAt = optional(r.ReferenceReplay), optional(r.ReferenceBuiltAt)
	if r.Drift.Records != nil {
		id, err := s.pinHealth(ctx, w, r, "records the monitor checked", "scoring records of the newest 60 days", "count", float64(*r.Drift.Records))
		if err != nil {
			return err
		}
		out.Records = &gen.PinnedCount{Label: "records checked", Value: float64(*r.Drift.Records), Unit: "records", Pin: id}
	}
	features, err := s.pinFeatures(ctx, w, r, m)
	if err != nil {
		return err
	}
	out.Features = features
	if r.Drift.Prediction != nil {
		p, err := s.pinFeature(ctx, w, r, *r.Drift.Prediction, 0)
		if err != nil {
			return err
		}
		out.Prediction = &p
	}
	out.Skew = convertSkew(r)
	return s.fillLabels(ctx, w, out, r)
}

func (s *Server) fillLabels(ctx context.Context, w *pin.Writer, out *gen.ModelHealth, r *health.Record) error {
	if strings.HasPrefix(out.Name, "goal-") {
		out.Labels = &gen.LabelDelay{NewestLabel: r.Labels.NewestLabel, HorizonDays: r.Labels.HorizonDays, Late: r.Labels.Late,
			Note: optional("Not counted: a goal model's label joins several outcomes, and the monitor does not build goal labels yet, so it cannot tell which records still wait.")}
	} else {
		id, err := s.pinHealth(ctx, w, r, "predictions that wait for a label", "records of the newest 60 days with no label yet", "count", float64(r.Labels.Waiting))
		if err != nil {
			return err
		}
		out.Labels = &gen.LabelDelay{NewestLabel: r.Labels.NewestLabel, Waiting: r.Labels.Waiting, HorizonDays: r.Labels.HorizonDays, Late: r.Labels.Late, Pin: &id}
	}
	if c, err := s.convertConcept(ctx, w, r); err != nil {
		return err
	} else if c != nil {
		out.Concept = c
	}
	out.Challenger, out.ShadowTable = r.Shadow.Challenger, optional(r.Shadow.Table)
	for _, p := range r.Shadow.Points {
		pid, err := s.pinHealth(ctx, w, r, fmt.Sprintf("challenger AUC on the labelled records of data version %d", p.DataVersion), "shadow scores joined to the labels that arrived since", "score", p.Challenger.AUC)
		if err != nil {
			return err
		}
		out.Points = append(out.Points, gen.ShadowPoint{DataVersion: p.DataVersion, ChampionVersion: p.ChampionVersion, ChallengerVersion: derefInt(p.ChallengerVersion),
			Records: p.Records, Positives: p.Positives, ChampionAuc: p.Champion.AUC, ChampionLow: p.Champion.Interval.Low, ChampionHigh: p.Champion.Interval.High,
			ChallengerAuc: p.Challenger.AUC, ChallengerLow: p.Challenger.Interval.Low, ChallengerHigh: p.Challenger.Interval.High, Pin: pid, ChallengerGain: &p.ChallengerGain,
			ChampionCalibration: p.ChampionCalib, ChallengerCalibration: p.ChallengerCalib})
	}
	return nil
}

func (s *Server) convertConcept(ctx context.Context, w *pin.Writer, r *health.Record) (*gen.ConceptDrift, error) {
	c := r.Concept
	if c.State == "" {
		return nil, nil
	}
	out := &gen.ConceptDrift{State: c.State, Text: conceptText(&c)}
	if c.New == nil || c.Test == nil || c.AUCGap == nil {
		return out, nil
	}
	id, err := s.pinHealth(ctx, w, r, "AUC on the new labels", fmt.Sprintf("%d new labels against %d test-set labels, 1,000 draws", c.New.Records, c.Test.Records), "score", c.New.AUC)
	out.TestAuc, out.NewAuc, out.NewLabels = &c.Test.AUC, &c.New.AUC, &c.New.Records
	out.GapLow, out.GapHigh, out.Pin = &c.AUCGap.Low, &c.AUCGap.High, &id
	return out, err
}

func conceptText(c *health.Concept) string {
	switch {
	case c.State == "not_measured":
		return "Not measured yet: " + c.Reason + "."
	case c.AUCGap == nil || c.New == nil || c.Test == nil:
		return c.State
	case c.State == health.Drifted:
		return fmt.Sprintf("Concept drift: AUC %.3f on %d new labels against %.3f on the test set; the difference is %.3f to %.3f.", c.New.AUC, c.New.Records, c.Test.AUC, c.AUCGap.Low, c.AUCGap.High)
	}
	return fmt.Sprintf("No concept drift: AUC %.3f on %d new labels against %.3f on the test set; the difference is %.3f to %.3f.", c.New.AUC, c.New.Records, c.Test.AUC, c.AUCGap.Low, c.AUCGap.High)
}

func (s *Server) pinFeatures(ctx context.Context, w *pin.Writer, r *health.Record, m *brain.Model) ([]gen.HealthFeature, error) {
	weights := map[string]float64{}
	if m != nil {
		for _, d := range m.Drivers {
			weights[strings.TrimSuffix(d.Feature, "_code")] = d.Weight
		}
	}
	out := make([]gen.HealthFeature, 0, len(r.Drift.Features))
	for i := range r.Drift.Features {
		f := r.Drift.Features[i]
		g, err := s.pinFeature(ctx, w, r, f, weights[f.Feature])
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, nil
}

func (s *Server) pinFeature(ctx context.Context, w *pin.Writer, r *health.Record, f health.Feature, weight float64) (gen.HealthFeature, error) {
	output := fmt.Sprintf("PSI %.4f (noise gives up to %.4f)", f.PSI, f.NullPSI)
	if f.KS != nil && f.NullKS != nil {
		output += fmt.Sprintf(", KS %.4f (noise gives up to %.4f)", *f.KS, *f.NullKS)
	}
	id, err := s.pinHealth(ctx, w, r, "PSI of "+labelOf(f.Feature), output, "score", f.PSI)
	g := gen.HealthFeature{Feature: f.Feature, Label: labelOf(f.Feature), Kind: f.Kind, Psi: f.PSI, NullPsi: f.NullPSI, Ks: f.KS, NullKs: f.NullKS,
		MissingRef: f.MissingRef, MissingNow: f.MissingNow, State: f.State, Bins: f.Bins, RefShares: f.RefShares, NowShares: f.NowShares, Pin: id}
	if weight > 0 {
		g.Importance = &weight
	}
	return g, err
}

func convertSkew(r *health.Record) []gen.HealthSkew {
	out := []gen.HealthSkew{}
	for _, name := range health.SkewedFeatures(r) {
		k := r.Skew[name]
		out = append(out, gen.HealthSkew{Feature: name, Label: labelOf(name), Psi: k.PSI, MissingTrain: k.MissingTrain, MissingScoring: k.MissingScoring, Skewed: k.Skewed})
	}
	return out
}

func convertSeries(records []health.Record) []gen.HealthPoint {
	out := make([]gen.HealthPoint, 0, len(records))
	for i := range records {
		h := &records[i]
		out = append(out, gen.HealthPoint{DataVersion: h.DataVersion, Replay: optional(health.ReplayWords(h.Replay)), State: h.State, Reason: health.Words(h.Reason), Drifted: intPtr(health.CountDrifted(h)), Note: optional(plantedNote(h))})
	}
	return out
}

func convertHealthCards(cards []health.Card) []gen.StepCard {
	out := make([]gen.StepCard, 0, len(cards))
	for _, c := range cards {
		link := c.Link
		out = append(out, gen.StepCard{Loop: 2, Number: c.Number, Name: c.Name, Does: c.Does, State: c.State, Text: c.Text, Next: optional(c.Next), Link: &link, Counts: []gen.PinnedCount{}})
	}
	return out
}

func intPtr(v int) *int { return &v }

func derefInt(v *int) int {
	if v == nil {
		return 0
	}
	return *v
}

// MonitorGate marks a ready table on each family it belongs to, and after the quiet time starts one monitor run within the caps.
func (s *Server) MonitorGate(ctx context.Context, e MonitorGateEvent) error {
	if s.deps.Health.Store == nil || s.deps.Home.Blobs == nil {
		return nil
	}
	ids, err := brain.ReadIndex(ctx, s.deps.Home.Blobs)
	if err != nil {
		return err
	}
	for _, id := range ids {
		f, _, err := s.loadFamily(ctx, id)
		if err != nil || !hasMember(f, e.Dataset) {
			continue
		}
		if err := s.gateFamily(ctx, f, e); err != nil {
			return fmt.Errorf("monitor gate of %s: %w", id, err)
		}
	}
	return nil
}

func hasMember(f home.Family, table string) bool {
	return slices.ContainsFunc(f.Members, func(m home.Member) bool { return m.Dataset == table })
}

func (s *Server) gateFamily(ctx context.Context, f home.Family, e MonitorGateEvent) error {
	st := s.deps.Health.Store
	if e.Phase == "mark" {
		return st.MarkReady(ctx, f.ID, e.ReadyAt)
	}
	last, err := st.LastReady(ctx, f.ID)
	if err != nil || last > e.ReadyAt {
		return err
	}
	now := s.deps.Now().UTC()
	reason, err := s.capReason(ctx, f.ID, now)
	if err != nil {
		return err
	}
	if reason != "" {
		slog.InfoContext(ctx, "monitor skipped", "family", f.ID, "reason", reason)
		return st.PutSkip(ctx, f.ID, fmt.Sprintf("The monitor skipped %s version %d: %s.", e.Dataset, e.Version, reason), now)
	}
	p, err := s.planFor(ctx, f)
	if err != nil || len(p.Supported()) == 0 || s.deps.Home.Brain == nil || s.deps.Health.MonitorJob == "" {
		return err
	}
	if err := s.deps.Home.Brain.StartBrain(ctx, s.deps.Health.MonitorJob, p); err != nil {
		return err
	}
	return st.PutSkip(ctx, f.ID, "", now)
}

func (s *Server) capReason(ctx context.Context, family string, now time.Time) (string, error) {
	st := s.deps.Health.Store
	cost, err := st.MonthCost(ctx, family, now)
	if err != nil {
		return "", err
	}
	if cost >= MonitorMonthlyUSD {
		return fmt.Sprintf("the monthly monitor cap of %.2f USD is reached (%.2f USD spent)", MonitorMonthlyUSD, cost), nil
	}
	ok, err := st.ReserveRun(ctx, family, now, MonitorRunsPerDay)
	if err != nil || ok {
		return "", err
	}
	return fmt.Sprintf("the family already had %d monitor runs today", MonitorRunsPerDay), nil
}

func (s *Server) newestHealth(ctx context.Context, family string, st brain.State) map[string]*health.Record {
	out := map[string]*health.Record{}
	for i := range st.Models {
		if st.Models[i].Version == 0 {
			continue
		}
		ref := st.Models[i].Name + "@" + family
		records, err := s.readHealth(ctx, ref)
		if err != nil {
			slog.WarnContext(ctx, "model health read failed", "ref", ref, "error", err)
		}
		out[ref] = health.Newest(records)
	}
	return out
}

func positive(n int) *int {
	if n <= 0 {
		return nil
	}
	return &n
}

func fillLoop(out *gen.ModelHealth, loop loopView, r *health.Record, m *brain.Model) {
	out.Steps, out.Attention, out.Next, out.ChallengerRole = loop.steps, optional(loop.attention), optional(loop.next), optional(loop.role)
	out.Champion, out.Previous, out.Measured = positive(loop.champion), positive(loop.previous), optional(loop.measured)
	out.GateText, out.BarText = optional(gateText(r)), optional(barText(m))
	if m != nil && len(m.Drivers) > 0 {
		out.WeightsVersion = positive(m.Version)
	}
}
