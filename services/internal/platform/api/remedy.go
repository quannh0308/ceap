package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"

	"github.com/quannh0308/ceap/services/internal/models/brain"
	"github.com/quannh0308/ceap/services/internal/models/health"
	"github.com/quannh0308/ceap/services/internal/models/remedy"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/prove/audit"
)

const gapsNote = "Error shares add up to 1 only within one feature's slices, its \"other\" or \"missing\" slice included."

var errRemedyConflict = errors.New("remedy conflict")

// RemedyCheckEvent is what the monitor job sends after it wrote a health record: CEAP runs the automatic rungs and the roll back check.
type RemedyCheckEvent struct {
	Ref         string `json:"ref"`
	DataVersion int    `json:"dataVersion"`
}

func pathOf(ref string) string {
	if strings.Contains(ref, "@") {
		return remedy.PathBrain
	}
	return remedy.PathProgram
}

func (s *Server) remedyFacts(ctx context.Context, ref string) (remedy.Facts, *brain.Model, error) {
	f := remedy.Facts{Ref: ref, Path: pathOf(ref), Decider: remedy.ModelDecide, Mode: remedy.Propose, Now: s.deps.Now(), Drivers: map[string]float64{}}
	records, err := s.readHealth(ctx, ref)
	if err != nil {
		return f, nil, err
	}
	f.Health = health.Newest(records)
	outcome, family := splitRef(ref)
	m, err := s.findModel(ctx, family, outcome)
	if err != nil {
		return f, nil, err
	}
	if m != nil {
		f.Decider = brain.DeciderOf(m)
		for _, d := range m.Drivers {
			f.Drivers[strings.TrimSuffix(d.Feature, "_code")] = d.Weight
		}
	} else if f.Health != nil && f.Health.Decider != "" {
		f.Decider = f.Health.Decider
	}
	err = s.readRemedyRecords(ctx, &f)
	return f, m, err
}

func (s *Server) readRemedyRecords(ctx context.Context, f *remedy.Facts) error {
	st := s.deps.Health.Remedy
	if st == nil {
		return nil
	}
	var err error
	if f.Mode, err = st.ReadMode(ctx, f.Ref); err != nil {
		return err
	}
	if f.Gaps, err = st.ReadGaps(ctx, f.Ref); err != nil {
		return err
	}
	if f.Events, err = st.ListEvents(ctx, f.Ref); err != nil {
		return err
	}
	if f.Proposal, err = st.ReadProposal(ctx, f.Ref, remedy.Retrain); err != nil {
		return err
	}
	if f.Spent, err = st.MonthSpent(ctx, f.Ref, s.deps.Now().UTC().Format("2006-01")); err != nil {
		return err
	}
	if f.Path == remedy.PathBrain {
		if f.Champion, f.Previous, err = st.ReadPointer(ctx, f.Ref); err != nil {
			return err
		}
	}
	f.Override, err = st.ReadOverride(ctx, f.Ref)
	return err
}

// championVersion is the version a model row names: the champion pointer when one is kept, else the brain state's version.
func (s *Server) championVersion(ctx context.Context, ref string, m *brain.Model) (int, error) {
	if s.deps.Health.Remedy == nil {
		return m.Version, nil
	}
	champion, _, err := s.deps.Health.Remedy.ReadPointer(ctx, ref)
	if err != nil || champion == 0 {
		return m.Version, err
	}
	return champion, nil
}

func (s *Server) GetModelRemedy(ctx context.Context, req gen.GetModelRemedyRequestObject) (gen.GetModelRemedyResponseObject, error) {
	out, err := s.remedyView(ctx, req.Name)
	return gen.GetModelRemedy200JSONResponse(out), err
}

func (s *Server) remedyView(ctx context.Context, ref string) (gen.ModelRemedy, error) {
	f, m, err := s.remedyFacts(ctx, ref)
	if err != nil {
		return gen.ModelRemedy{}, err
	}
	f.Attention = s.attentionFor(ctx, f, m)
	d := remedy.Decide(remedy.InputOf(f, false))
	rows := remedy.Rows(f, remedy.EvidenceOf(f))
	outcome, _ := splitRef(ref)
	out := gen.ModelRemedy{Ref: ref, Name: outcome, Path: f.Path, Mode: f.Mode, Decider: optional(f.Decider), Next: remedy.Next(f, d, rows), Rungs: convertRungs(rows), History: convertEvents(f.Events)}
	out.Verdict = remedyVerdict(d)
	if d.Rung != remedy.None {
		out.Rung = intPtr(d.Rung)
	}
	if f.Health != nil {
		out.DataVersion = intPtr(f.Health.DataVersion)
	}
	out.Champion = positive(championOf(f, m))
	if f.Previous > 0 {
		out.Previous = intPtr(f.Previous)
	}
	out.CanRollBack, out.RollBack = rollBackOffer(f)
	_, judged := remedy.AutoRollback(f)
	out.Judged = optional(judged)
	return out, nil
}

func remedyVerdict(d remedy.Decision) string {
	if d.Rung == remedy.None {
		return "No rung's trigger holds: " + d.Reason + "."
	}
	return fmt.Sprintf("Rung %d, %s: %s.", d.Rung, remedy.Names[d.Rung], d.Reason)
}

func (s *Server) attentionFor(ctx context.Context, f remedy.Facts, m *brain.Model) string {
	if text := attentionStep(m, f.Health); text != "" || f.Path != remedy.PathProgram {
		return text
	}
	return s.programAttention(ctx, f.Ref)
}

// attentionStep is the next step when the newest version failed its label checks; the fix comes first.
func attentionStep(m *brain.Model, r *health.Record) string {
	switch {
	case m != nil && m.State == "failed_checks":
		return fmt.Sprintf("Fix the label checks first: version %d failed them (%s). Load more labelled records, then learn again.", m.Version, m.Reason)
	case r != nil && r.State == health.Attention && strings.Contains(r.Reason, "label checks"):
		return "Fix the label checks first: " + health.Words(r.Reason) + ". Load more labelled records, then train again."
	}
	return ""
}

func rollBackOffer(f remedy.Facts) (offered bool, text *string) {
	switch {
	case f.Override != nil && f.Override.ForModel == f.Champion && f.Override.Rung >= 0 && overrideActive(f.Override):
		return true, optional(fmt.Sprintf("Roll back undoes rung %d, %s, and keeps version %d as the champion.", f.Override.Rung, strings.ToLower(remedy.Names[f.Override.Rung]), f.Champion))
	case f.Path == remedy.PathBrain && f.Champion > 0 && f.Previous > 0:
		return true, optional(fmt.Sprintf("Roll back makes version %d the champion again; version %d becomes the version kept for roll back.", f.Previous, f.Champion))
	case f.Path == remedy.PathProgram:
		return false, optional("The response model rolls back from its training history; this view does not move its pointer.")
	}
	return false, optional("Nothing to roll back: no earlier champion is kept.")
}

func overrideActive(o *remedy.Override) bool {
	return o.Decider != "" || o.Calibrator != nil || o.TopCut != nil
}

func convertRungs(rows []remedy.Row) []gen.RemedyRung {
	out := make([]gen.RemedyRung, 0, len(rows))
	for i := range rows {
		r := &rows[i]
		g := gen.RemedyRung{Rung: r.Rung, Name: r.Name, Applies: r.Applies, Trigger: r.Trigger, TriggerText: r.TriggerText, Gate: r.Gate, GateText: r.Detail, Who: r.Who, CapUsd: r.CapUSD, UsedUsd: r.UsedUSD}
		if r.CostUSD > 0 {
			g.CostUsd = &r.CostUSD
		}
		if r.Proposal {
			g.Proposal = &r.Proposal
		}
		if r.Accepted {
			g.Accepted = &r.Accepted
		}
		out = append(out, g)
	}
	return out
}

func convertEvents(events []remedy.Event) []gen.RemedyEvent {
	out := make([]gen.RemedyEvent, 0, len(events))
	for i := len(events) - 1; i >= 0; i-- {
		e := events[i]
		g := gen.RemedyEvent{At: e.At, Rung: e.Rung, Action: e.Action, Text: strings.ReplaceAll(e.Text, "is kept in PREV", "is the version kept for roll back")}
		if e.Version > 0 {
			g.Version = intPtr(e.Version)
		}
		out = append(out, g)
	}
	return out
}

func (s *Server) PutModelRemedy(ctx context.Context, req gen.PutModelRemedyRequestObject) (gen.PutModelRemedyResponseObject, error) {
	if req.Body == nil || (req.Body.Mode != remedy.Off && req.Body.Mode != remedy.Propose && req.Body.Mode != remedy.Auto) {
		return gen.PutModelRemedy400JSONResponse{BadRequestJSONResponse: gen.BadRequestJSONResponse{Code: "bad_mode", Message: "mode is off, propose or auto"}}, nil
	}
	if s.deps.Health.Remedy == nil {
		return nil, errors.New("this stage keeps no remedy records")
	}
	old, err := s.deps.Health.Remedy.ReadMode(ctx, req.Name)
	if err != nil {
		return nil, err
	}
	if err := s.deps.Health.Remedy.PutMode(ctx, req.Name, req.Body.Mode); err != nil {
		return nil, err
	}
	if err := s.recordRemedy(ctx, req.Name, "set", fmt.Sprintf("set the remedy mode of %s to %s", req.Name, req.Body.Mode), old, req.Body.Mode); err != nil {
		return nil, err
	}
	if old != req.Body.Mode {
		e := remedy.Event{Rung: remedy.None, Action: "mode", Text: fmt.Sprintf("A person set the mode from %s to %s.", cmpText(old == "", remedy.Propose, old), req.Body.Mode)}
		if err := s.deps.Health.Remedy.AddEvent(ctx, req.Name, e); err != nil {
			return nil, err
		}
	}
	out, err := s.remedyView(ctx, req.Name)
	return gen.PutModelRemedy200JSONResponse(out), err
}

func (s *Server) recordRemedy(ctx context.Context, ref, verb, text, before, after string) error {
	return s.record(ctx, audit.Entry{Verb: verb, Text: text, Before: before, After: after,
		Object: audit.Object{Kind: "model", ID: ref, Label: ref, To: "/models/" + ref + "/remedy"}})
}

func (s *Server) RunModelRemedy(ctx context.Context, req gen.RunModelRemedyRequestObject) (gen.RunModelRemedyResponseObject, error) {
	f, _, err := s.remedyFacts(ctx, req.Name)
	if err != nil {
		return nil, err
	}
	if err := s.acceptRung(ctx, f, req.Rung, "a person"); err != nil {
		if errors.Is(err, errRemedyConflict) {
			return gen.RunModelRemedy409JSONResponse{ConflictJSONResponse: gen.ConflictJSONResponse{Code: "remedy_conflict", Message: err.Error()}}, nil
		}
		return nil, err
	}
	out, err := s.remedyView(ctx, req.Name)
	return gen.RunModelRemedy200JSONResponse(out), err
}

func (s *Server) acceptRung(ctx context.Context, f remedy.Facts, rung int, who string) error {
	rows := remedy.Rows(f, remedy.EvidenceOf(f))
	if rung < 0 || rung >= len(rows) || !rows[rung].Applies {
		return fmt.Errorf("%w: rung %d does not apply to %s", errRemedyConflict, rung, f.Ref)
	}
	switch {
	case rung == remedy.Retrain:
		return s.acceptRetrain(ctx, f, who)
	case rung >= remedy.FixFeatures:
		if !rows[rung].Trigger {
			return fmt.Errorf("%w: the trigger of rung %d does not hold", errRemedyConflict, rung)
		}
		return s.noteRung(ctx, f, rung, "accepted", fmt.Sprintf("%s accepted rung %d, %s; CEAP changes no model.", capital(who), rung, strings.ToLower(remedy.Names[rung])))
	case rows[rung].Gate != remedy.GatePassed:
		return fmt.Errorf("%w: the gate of rung %d has not passed", errRemedyConflict, rung)
	case !measuredOnChampion(f):
		return fmt.Errorf("%w: the gate was measured on version %d, not on the champion", errRemedyConflict, f.Health.ModelVersion)
	}
	return s.applyOverride(ctx, f, rung, who)
}

func capital(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func (s *Server) noteRung(ctx context.Context, f remedy.Facts, rung int, action, text string) error {
	e := remedy.Event{Rung: rung, Action: action, Text: text}
	if f.Health != nil {
		e.DataVersion = f.Health.DataVersion
	}
	if err := s.deps.Health.Remedy.AddEvent(ctx, f.Ref, e); err != nil {
		return err
	}
	return s.recordRemedy(ctx, f.Ref, action, text, "", "")
}

func (s *Server) acceptRetrain(ctx context.Context, f remedy.Facts, who string) error {
	p := f.Proposal
	if p == nil || p.State != "waiting" || f.Path != remedy.PathBrain || p.Version <= f.Champion {
		return fmt.Errorf("%w: no retrain proposal waits for %s", errRemedyConflict, f.Ref)
	}
	reason := fmt.Sprintf("version %d became the champion: %s accepted the retrain proposal", p.Version, who)
	if err := s.deps.Health.Remedy.MovePointer(ctx, f.Ref, p.Version, f.Champion, reason); err != nil {
		return err
	}
	p.State = "accepted"
	if err := s.deps.Health.Remedy.PutProposal(ctx, f.Ref, remedy.Retrain, *p); err != nil {
		return err
	}
	text := fmt.Sprintf("%s accepted the retrain: version %d replaces version %d (AUC %.3f against %.3f). The score tables follow at the next learn run.", capital(who), p.Version, f.Champion, p.AUC, p.CurrentAUC)
	return s.noteChange(ctx, f, remedy.Event{Rung: remedy.Retrain, Action: "accepted", Text: text, Version: p.Version}, strconv.Itoa(f.Champion), strconv.Itoa(p.Version))
}

func (s *Server) noteChange(ctx context.Context, f remedy.Facts, e remedy.Event, before, after string) error {
	if f.Health != nil {
		e.DataVersion = f.Health.DataVersion
	}
	if err := s.deps.Health.Remedy.AddEvent(ctx, f.Ref, e); err != nil {
		return err
	}
	return s.recordRemedy(ctx, f.Ref, e.Action, e.Text, before, after)
}

func (s *Server) applyOverride(ctx context.Context, f remedy.Facts, rung int, who string) error {
	l := f.Health.Ladder
	o := remedy.Override{ForModel: f.Champion, Rung: rung, DataVersion: f.Health.DataVersion, Previous: f.Override}
	if f.Override != nil {
		o.Version = f.Override.Version
	}
	o.Version++
	text := ""
	switch rung {
	case remedy.RuleDecides:
		o.Decider, text = remedy.RuleDecide, fmt.Sprintf("the rule decides instead of version %d: it beats it on new labels (gain %+.1f%% to %+.1f%%)", f.Champion, 100*l.Rule.Low, 100*l.Rule.High)
	case remedy.Recalibrate:
		o.Calibrator, text = l.Recalibrate.Map, fmt.Sprintf("a new calibration map, version %d: calibration error %.3f instead of %.3f on the newest 30%% of new labels", o.Version, l.Recalibrate.New, l.Recalibrate.Current)
	case remedy.Retune:
		cut := l.Retune.NewCut
		o.TopCut, text = &cut, fmt.Sprintf("a new risk cut, version %d: %.4f instead of %.4f", o.Version, l.Retune.NewCut, l.Retune.OldCut)
	}
	if err := s.deps.Health.Remedy.PutOverride(ctx, f.Ref, o); err != nil {
		return err
	}
	if owned, ok := s.recipeOwner(ctx, f.Ref); ok {
		if err := s.recipeMove(ctx, owned, rung, who, text); err != nil {
			return err
		}
	}
	full := fmt.Sprintf("%s ran rung %d, %s: %s. The score tables follow at the next learn run.", capital(who), rung, strings.ToLower(remedy.Names[rung]), text)
	return s.noteChange(ctx, f, remedy.Event{Rung: rung, Action: "applied", Text: full, Version: o.Version}, "", "override "+strconv.Itoa(o.Version))
}

func (s *Server) RollbackModel(ctx context.Context, req gen.RollbackModelRequestObject) (gen.RollbackModelResponseObject, error) {
	f, _, err := s.remedyFacts(ctx, req.Name)
	if err != nil {
		return nil, err
	}
	if err := s.rollBack(ctx, f, "a person"); err != nil {
		if errors.Is(err, errRemedyConflict) {
			return gen.RollbackModel409JSONResponse{ConflictJSONResponse: gen.ConflictJSONResponse{Code: "nothing_to_roll_back", Message: err.Error()}}, nil
		}
		return nil, err
	}
	out, err := s.remedyView(ctx, req.Name)
	return gen.RollbackModel200JSONResponse(out), err
}

func (s *Server) rollBack(ctx context.Context, f remedy.Facts, who string) error {
	if ok, _ := rollBackOffer(f); !ok {
		return fmt.Errorf("%w: %s keeps nothing to roll back to", errRemedyConflict, f.Ref)
	}
	if o := f.Override; o != nil && o.ForModel == f.Champion && overrideActive(o) {
		back := remedy.Override{Version: o.Version + 1, ForModel: f.Champion, Rung: -1, Previous: o}
		if o.Previous != nil && o.Previous.ForModel == f.Champion {
			back = *o.Previous
			back.Version, back.Previous = o.Version+1, o
		}
		if err := s.deps.Health.Remedy.PutOverride(ctx, f.Ref, back); err != nil {
			return err
		}
		text := fmt.Sprintf("%s rolled back rung %d, %s, of version %d.", capital(who), o.Rung, strings.ToLower(remedy.Names[o.Rung]), f.Champion)
		return s.noteChange(ctx, f, remedy.Event{Rung: o.Rung, Action: "rolled_back", Text: text, Version: back.Version}, "override "+strconv.Itoa(o.Version), "override "+strconv.Itoa(back.Version))
	}
	reason := fmt.Sprintf("%s rolled back to version %d", who, f.Previous)
	if err := s.deps.Health.Remedy.MovePointer(ctx, f.Ref, f.Previous, f.Champion, reason); err != nil {
		return err
	}
	text := fmt.Sprintf("%s rolled back: version %d is the champion again, and version %d is the version kept for roll back. The score tables follow at the next learn run.", capital(who), f.Previous, f.Champion)
	return s.noteChange(ctx, f, remedy.Event{Rung: remedy.Retrain, Action: "rolled_back", Text: text, Version: f.Previous}, strconv.Itoa(f.Champion), strconv.Itoa(f.Previous))
}

// RemedyCheck runs after each health record: the automatic roll back first, then the rung the ladder picks, within its mode and caps.
func (s *Server) RemedyCheck(ctx context.Context, e RemedyCheckEvent) error {
	if s.deps.Health.Remedy == nil || e.Ref == "" {
		return nil
	}
	f, m, err := s.remedyFacts(ctx, e.Ref)
	if err != nil || f.Health == nil || f.Health.DataVersion != e.DataVersion {
		return err
	}
	if back, why := remedy.AutoRollback(f); back {
		slog.InfoContext(ctx, "automatic roll back", "ref", e.Ref, "why", why)
		return s.rollBack(ctx, f, "CEAP")
	}
	f.Attention = s.attentionFor(ctx, f, m)
	d := remedy.Decide(remedy.InputOf(f, false))
	if owned, ok := s.recipeOwner(ctx, e.Ref); ok && d.Rung == remedy.Retrain && !done(f.Events, d.Rung, e.DataVersion) {
		return s.recipeRetrain(ctx, f, owned)
	}
	if d.Rung == remedy.None || d.Rung >= remedy.Retrain || done(f.Events, d.Rung, e.DataVersion) {
		return nil
	}
	rows := remedy.Rows(f, remedy.EvidenceOf(f))
	if rows[d.Rung].Gate != remedy.GatePassed || !measuredOnChampion(f) {
		return nil
	}
	if d.Action == remedy.ActRun {
		return s.applyOverride(ctx, f, d.Rung, "CEAP")
	}
	return s.noteRung(ctx, f, d.Rung, map[bool]string{true: "capped", false: "proposed"}[d.Capped], fmt.Sprintf("Rung %d, %s, passed its gate and waits for a person: %s.", d.Rung, strings.ToLower(remedy.Names[d.Rung]), d.Reason))
}

// measuredOnChampion says whether the monitor measured the gate on the version that decides now.
func measuredOnChampion(f remedy.Facts) bool {
	return f.Health != nil && (f.Decider != remedy.ModelDecide || f.Path != remedy.PathBrain || f.Health.ModelVersion == f.Champion)
}

func done(events []remedy.Event, rung, version int) bool {
	for _, e := range events {
		if e.Rung == rung && e.DataVersion == version {
			return true
		}
	}
	return false
}

// addRemedy gives each outcome of a learn run its remedy mode and whether the one retrain of the week is still free.
func (s *Server) addRemedy(ctx context.Context, p *brain.Plan) error {
	st := s.deps.Health.Remedy
	if st == nil {
		return nil
	}
	for i := range p.Outcomes {
		ref := p.Outcomes[i].Name + "@" + p.Dataset
		mode, err := st.ReadMode(ctx, ref)
		if err != nil {
			return err
		}
		events, err := st.ListEvents(ctx, ref)
		if err != nil {
			return err
		}
		p.Outcomes[i].Remedy = &brain.RemedyPlan{Mode: mode, Retrain: !remedy.RetrainThisWeek(events, s.deps.Now())}
	}
	return nil
}
