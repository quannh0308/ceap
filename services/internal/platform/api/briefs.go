package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/lambda/types"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/models/brain"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/understand/brief"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

var (
	ErrBriefStoreMissing = errors.New("this stage keeps no briefs")
	ErrProposalNotFound  = errors.New("proposal not found")
)

// BriefLater reads a saved brief in the background.
type BriefLater interface {
	ReadBriefLater(ctx context.Context, datasetID string) error
}

type readBriefEvent struct {
	ReadBrief string `json:"readBrief"`
}

func (m LambdaMiner) ReadBriefLater(ctx context.Context, datasetID string) error {
	body, err := json.Marshal(readBriefEvent{ReadBrief: datasetID})
	if err != nil {
		return fmt.Errorf("encode brief event of %s: %w", datasetID, err)
	}
	in := &lambda.InvokeInput{FunctionName: aws.String(m.Function), InvocationType: types.InvocationTypeEvent, Payload: body}
	if _, err := m.Client.Invoke(ctx, in); err != nil {
		return fmt.Errorf("start reading the brief of %s: %w", datasetID, err)
	}
	return nil
}

func (s *Server) readBriefStore(ctx context.Context, id string) (brief.Stored, error) {
	if s.deps.Home.Blobs == nil {
		return brief.Stored{}, nil
	}
	return brief.ReadStored(ctx, s.deps.Home.Blobs, id)
}

func (s *Server) GetDataBrief(ctx context.Context, req gen.GetDataBriefRequestObject) (gen.GetDataBriefResponseObject, error) {
	if err := dataset.ValidateDatasetID(req.Id); err != nil {
		return nil, err
	}
	st, err := s.readLinkedBrief(ctx, req.Id)
	return gen.GetDataBrief200JSONResponse(convertBrief(req.Id, st)), err
}

func (s *Server) readLinkedBrief(ctx context.Context, id string) (brief.Stored, error) {
	st, err := s.readBriefStore(ctx, id)
	if err != nil || len(st.Read.Goals) == 0 {
		return st, err
	}
	if f, _, ferr := s.loadFamily(ctx, id); ferr == nil {
		st.Read = brief.LinkRead(f, st.Read)
	}
	return st, nil
}

func (s *Server) PutDataBrief(ctx context.Context, req gen.PutDataBriefRequestObject) (gen.PutDataBriefResponseObject, error) {
	if _, _, err := s.loadFamily(ctx, req.Id); err != nil {
		return nil, err
	}
	if s.deps.Home.Blobs == nil {
		return nil, ErrBriefStoreMissing
	}
	_, err := brief.AddVersion(ctx, s.deps.Home.Blobs, req.Id, req.Body.Text, s.deps.Person(ctx), s.deps.Now())
	if errors.Is(err, brief.ErrBadBrief) {
		return nil, &dataset.FieldError{Field: "text", Reason: err.Error()}
	}
	if err != nil {
		return nil, err
	}
	if s.deps.BriefLater != nil {
		err = s.deps.BriefLater.ReadBriefLater(ctx, req.Id)
	} else {
		err = s.ReadBrief(ctx, req.Id)
	}
	if err != nil {
		return nil, err
	}
	st, err := brief.ReadStored(ctx, s.deps.Home.Blobs, req.Id)
	if err != nil {
		return nil, err
	}
	return gen.PutDataBrief200JSONResponse(convertBrief(req.Id, st)), nil
}

// ReadBrief reads the latest brief into checked claims and goals, then learns the goals' own outcomes.
func (s *Server) ReadBrief(ctx context.Context, id string) error {
	f, _, err := s.loadFamily(ctx, id)
	if err != nil {
		return err
	}
	st, err := s.readBriefStore(ctx, id)
	if err != nil || s.deps.Home.Blobs == nil {
		return err
	}
	if s.deps.Briefs == nil || s.deps.Readouts.Queries == nil {
		st.Read = brief.Read{Version: st.Read.Version, State: brief.StateFailed, Error: "this stage has no stage model or query runner", Claims: []brief.Claim{}}
		return brief.WriteStored(ctx, s.deps.Home.Blobs, id, st, s.deps.Now())
	}
	st.Read = brief.Process(ctx, s.deps.Briefs, s.deps.Readouts.Queries, f, st, s.deps.Now())
	if err := brief.WriteStored(ctx, s.deps.Home.Blobs, id, st, s.deps.Now()); err != nil {
		return err
	}
	if len(brief.GoalOutcomes(st.Read.Goals)) == 0 || s.deps.Home.Learn == nil {
		return nil
	}
	_, err = brain.StartLearning(ctx, s.deps.Home.Blobs, s.deps.Home.Learn, s.brainPlan(f, st), familyRows(f), s.deps.Now().UTC())
	if err != nil {
		slog.WarnContext(ctx, "learning the brief's goals did not start", "dataset", id, "error", err)
	}
	return nil
}

func (s *Server) brainPlan(f home.Family, st brief.Stored) brain.Plan {
	return brain.PlanOutcomes(f).WithGoals(brief.GoalOutcomes(st.Read.Goals))
}

func (s *Server) planFor(ctx context.Context, f home.Family) (brain.Plan, error) {
	st, err := s.readBriefStore(ctx, f.ID)
	return s.brainPlan(f, st), err
}

func (s *Server) ListDataClaims(ctx context.Context, req gen.ListDataClaimsRequestObject) (gen.ListDataClaimsResponseObject, error) {
	if err := dataset.ValidateDatasetID(req.Id); err != nil {
		return nil, err
	}
	st, err := s.readLinkedBrief(ctx, req.Id)
	b := convertBrief(req.Id, st)
	return gen.ListDataClaims200JSONResponse(gen.DataClaims{Id: req.Id, Mode: b.Mode, State: b.State, Claims: b.Claims}), err
}

func (s *Server) ListDataProposals(ctx context.Context, req gen.ListDataProposalsRequestObject) (gen.ListDataProposalsResponseObject, error) {
	out, _, err := s.buildProposals(ctx, req.Id)
	return gen.ListDataProposals200JSONResponse(out), err
}

func (s *Server) buildProposals(ctx context.Context, id string) (gen.DataProposals, []brief.Proposal, error) {
	x, actions, err := s.suggestActions(ctx, id)
	if err != nil {
		return gen.DataProposals{}, nil, err
	}
	st, err := s.readBriefStore(ctx, x.Family.ID)
	if err != nil {
		return gen.DataProposals{}, nil, err
	}
	st.Read = brief.LinkRead(x.Family, st.Read)
	in := brief.Inputs{Family: x.Family, Plan: s.brainPlan(x.Family, st), Actions: actions, Claims: st.Read.Claims, Records: map[string]brief.Record{}}
	if s.deps.Home.Blobs != nil {
		if in.Brain, _, err = brain.ReadState(ctx, s.deps.Home.Blobs, x.Family.ID); err != nil {
			return gen.DataProposals{}, nil, err
		}
	}
	goals := brief.LinkApps(x.Family, brief.MergeGoals(st.Read.Goals, brief.DataGoals(x.Family, in.Plan, x.Questions, actions)))
	if err := s.readRecords(ctx, x.Family.ID, goals, in.Records); err != nil {
		return gen.DataProposals{}, nil, err
	}
	proposals := brief.Assemble(in, goals)
	if s.deps.Home.Blobs != nil {
		if err := brief.WriteGoals(ctx, s.deps.Home.Blobs, x.Family.ID, st.Mode(), goals, s.deps.Now()); err != nil {
			return gen.DataProposals{}, nil, err
		}
	}
	out := gen.DataProposals{Id: x.Family.ID, Mode: st.Mode(), State: briefState(st), Proposals: make([]gen.GoalProposal, 0, len(proposals))}
	if st.Mode() == brief.ModeDataOnly {
		out.Reason = optionalText("no brief yet, so CEAP proposes goals from the data alone and states its assumptions")
	}
	for i := range proposals {
		out.Proposals = append(out.Proposals, convertGoalProposal(&proposals[i]))
	}
	if err := s.addBusiness(ctx, x.Family, &out); err != nil {
		return gen.DataProposals{}, nil, err
	}
	return out, proposals, nil
}

// addBusiness puts on the proposals the business actions the family's ranked answers make, with the ask check. A run
// that cannot be read leaves the reason, never the proposals.
func (s *Server) addBusiness(ctx context.Context, f home.Family, out *gen.DataProposals) error {
	out.Business = &[]gen.BusinessAction{}
	if s.deps.Home.Blobs == nil {
		return nil
	}
	qs, p, reason, err := s.familyAsked(ctx, f)
	if err != nil {
		slog.WarnContext(ctx, "read the questions for business actions failed", "family", f.ID, "error", err)
		reason = "the questions could not be read: " + err.Error()
	}
	if reason != "" {
		out.BusinessReason = &reason
		if reason == AskingReason {
			out.BusinessAsking = new(bool)
			*out.BusinessAsking = true
		}
		return nil
	}
	ask := cube.CheckAsk(f.Table(p.Dataset), p.Shape)
	list := s.leadWithModel(ctx, f.ID, p.Version, cube.BusinessActions(qs, ask))
	if err := convertJSON(struct {
		Business []cube.BusinessAction `json:"business"`
		Ask      cube.AskCheck         `json:"ask"`
	}{list, ask}, out); err != nil {
		return err
	}
	if err := s.addAccept(ctx, f.ID, qs.Guidance, list, *out.Business); err != nil {
		return err
	}
	t, err := s.readGuidanceTest(ctx, f)
	if err != nil || t == nil {
		return err
	}
	for i := range *out.Business {
		if a := &(*out.Business)[i]; a.Guidance != nil {
			g := convertGuidanceTest(*t, p.Version)
			a.Test = &g
		}
	}
	return nil
}

// convertJSON copies a value into its generated API type through their shared JSON names.
func convertJSON(from, to any) error {
	body, err := json.Marshal(from)
	if err != nil {
		return fmt.Errorf("encode %T: %w", from, err)
	}
	if err := json.Unmarshal(body, to); err != nil {
		return fmt.Errorf("decode %T: %w", to, err)
	}
	return nil
}

func (s *Server) readRecords(ctx context.Context, id string, goals []brief.Goal, into map[string]brief.Record) error {
	if s.deps.Home.Blobs == nil {
		return nil
	}
	for n := range goals {
		g := &goals[n]
		r, err := brief.ReadRecord(ctx, s.deps.Home.Blobs, id, g.ID)
		if err != nil {
			return err
		}
		into[g.ID] = r
	}
	return nil
}

func (s *Server) DecideDataProposal(ctx context.Context, req gen.DecideDataProposalRequestObject) (gen.DecideDataProposalResponseObject, error) {
	if s.deps.Home.Blobs == nil {
		return nil, ErrBriefStoreMissing
	}
	_, proposals, err := s.buildProposals(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(proposals, func(p brief.Proposal) bool { return p.Goal.ID == req.Goal })
	if i < 0 {
		return nil, fmt.Errorf("decide %s on %s: %w", req.Goal, req.Id, ErrProposalNotFound)
	}
	if !slices.Contains([]string{brief.DecideAccept, brief.DecideEdit, brief.DecideReject}, req.Body.Decision) {
		return nil, &dataset.FieldError{Field: "decision", Reason: "must be accept, edit or reject"}
	}
	p := proposals[i]
	if l, broken := brief.BreaksLimit(p.Limits, derefText(req.Body.Cadence)); broken {
		return nil, &dataset.FieldError{Field: "cadence", Reason: fmt.Sprintf("daily breaks your limit %q", l.Text)}
	}
	if req.Body.Decision == brief.DecideAccept && !p.Accept.Enabled {
		return nil, &dataset.FieldError{Field: "decision", Reason: p.Accept.Text}
	}
	d := brief.Decision{Decision: req.Body.Decision, At: s.deps.Now().UTC(), Actor: s.deps.Person(ctx), Note: derefText(req.Body.Note), Cadence: derefText(req.Body.Cadence)}
	if req.Body.Actions != nil {
		d.Actions = *req.Body.Actions
	}
	if d.Decision == brief.DecideAccept {
		if d.Started, err = s.startProposal(ctx, req.Id, p, d); err != nil {
			return nil, err
		}
		d.Titles = stepTitles(p.Steps, d.Started)
	}
	rec, err := brief.AddDecision(ctx, s.deps.Home.Blobs, req.Id, req.Goal, d, s.deps.Now())
	if err != nil {
		return nil, err
	}
	p.State, p.Decisions = rec.State, rec.Decisions
	if err := s.recordDecision(ctx, req.Id, &p, d); err != nil {
		return nil, err
	}
	return gen.DecideDataProposal200JSONResponse(convertGoalProposal(&p)), nil
}

func stepTitles(steps []brief.Step, ids []string) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		i := slices.IndexFunc(steps, func(s brief.Step) bool { return s.ID == id })
		if i < 0 {
			out = append(out, id)
			continue
		}
		out = append(out, steps[i].Title)
	}
	return out
}

func derefText(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}

func (s *Server) startProposal(ctx context.Context, id string, p brief.Proposal, d brief.Decision) ([]string, error) {
	rec, err := brief.ReadRecord(ctx, s.deps.Home.Blobs, id, p.Goal.ID)
	if err != nil {
		return nil, err
	}
	edit, _ := rec.LastEdit()
	settings := brief.Settings(p.Limits)
	settings.Cadence = firstText(d.Cadence, edit.Cadence, settings.Cadence)
	chosen := d.Actions
	if len(chosen) == 0 {
		chosen = edit.Actions
	}
	x, all, err := s.suggestActions(ctx, id)
	if err != nil {
		return nil, err
	}
	var started []string
	for n := range p.Steps {
		step := &p.Steps[n]
		if len(chosen) > 0 && !slices.Contains(chosen, step.ID) {
			continue
		}
		a, ok := home.FindAction(all, step.ID)
		if !ok || !startable(a) {
			continue
		}
		if err := s.startWithSettings(ctx, x, a, settings); err != nil {
			return nil, fmt.Errorf("start %s for proposal %s: %w", a.ID, p.Goal.ID, err)
		}
		started = append(started, a.ID)
	}
	return started, nil
}

func firstText(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func startable(a home.Action) bool {
	return brief.Startable(a.Kind)
}

func (s *Server) startWithSettings(ctx context.Context, x home.Facts, a home.Action, c brief.CampaignSettings) error {
	var err error
	switch a.Kind {
	case home.KindCampaign:
		a.Holdout, a.CooldownDays = max(a.Holdout, c.Holdout), c.CooldownDays
		body := gen.StartAction{}
		if c.Cadence != "" {
			body.Cadence = &c.Cadence
		}
		_, err = s.startCampaign(ctx, x.Family, a, body)
	case home.KindDataRequest:
		_, err = s.startDataRequest(ctx, a)
	case home.KindStatus:
		_, err = s.turnStatusOn(ctx, x, a)
	}
	return err
}

func briefState(st brief.Stored) string {
	if st.Read.State == "" {
		return brief.StateNone
	}
	return st.Read.State
}

func convertBrief(id string, st brief.Stored) gen.DataBrief {
	out := gen.DataBrief{Id: id, Mode: st.Mode(), State: briefState(st), Versions: []gen.BriefVersion{}, Claims: convertClaims(st.Read.Claims)}
	for _, v := range st.Versions {
		out.Versions = append(out.Versions, gen.BriefVersion{Version: v.Version, Author: optionalText(v.Author), SavedAt: v.SavedAt, Chars: len([]rune(v.Text))})
	}
	if v, ok := st.Latest(); ok {
		out.Text, out.Version, out.Author, out.SavedAt = &v.Text, &v.Version, optionalText(v.Author), &v.SavedAt
	}
	switch {
	case st.Mode() == brief.ModeDataOnly:
		out.Reason = optionalText("no brief yet, so CEAP works from the data alone")
	case st.Read.Error != "":
		out.Reason = optionalText(st.Read.Error)
	}
	return out
}

func convertClaims(claims []brief.Claim) []gen.Claim {
	out := make([]gen.Claim, 0, len(claims))
	for k := range claims {
		c := &claims[k]
		cols := c.Columns()
		if cols == nil {
			cols = []string{}
		}
		nums := make([]gen.Measured, 0, len(c.Check.Numbers))
		for _, n := range c.Check.Numbers {
			nums = append(nums, gen.Measured{Name: n.Name, Value: n.Value})
		}
		check := gen.ClaimCheck{Result: firstText(c.Check.Result, brief.CannotTest), Template: firstText(c.Check.Template, brief.TemplateNone), Detail: c.Check.Detail, Numbers: nums, Sql: optionalText(c.Check.SQL)}
		out = append(out, gen.Claim{Id: c.ID, Kind: c.Kind, Text: c.Text, Sentence: c.Sentence, Table: optionalText(c.Table), Columns: cols, Check: check})
	}
	return out
}

func convertGoalProposal(p *brief.Proposal) gen.GoalProposal {
	o := p.Goal.Outcome
	out := gen.GoalProposal{Goal: p.Goal.ID, Title: p.Goal.Title, Source: p.Goal.Source, State: p.State, Summary: optionalText(p.Summary),
		Outcome: gen.GoalOutcome{Name: o.Name, Label: o.Label, State: o.State, Reason: optionalText(o.Reason), Sql: optionalText(o.SQL), Basis: optionalText(o.Basis)},
		Accept:  gen.ProposalAccept{Enabled: p.Accept.Enabled, Text: p.Accept.Text},
		Saw:     []gen.ProposalFact{}, Actions: []gen.ProposalAction{}, Risks: orNone(p.Risks), Questions: orNone(p.Questions),
		Limits: []gen.ProposalLimit{}, Assumptions: orNone(p.Goal.Assumptions), Decisions: []gen.GoalDecision{},
		Expected: gen.ProposalExpected{Decider: p.Expected.Decider, Value: p.Expected.Value, Noun: optionalText(p.Expected.Noun), Text: p.Expected.Text}}
	if o.Examples > 0 {
		out.Outcome.Examples, out.Outcome.Positives = &o.Examples, &o.Positives
	}
	if len(p.Goal.Claims) > 0 {
		out.Claims = &p.Goal.Claims
	}
	if len(p.Shared) > 0 {
		out.SharedWith = &p.Shared
	}
	for _, f := range p.Saw {
		out.Saw = append(out.Saw, gen.ProposalFact{Text: f.Text, Source: f.Source})
	}
	for n := range p.Steps {
		a := &p.Steps[n]
		out.Actions = append(out.Actions, gen.ProposalAction{Id: a.ID, Title: a.Title, Kind: a.Kind, Count: a.Count, Unit: a.Unit, Cadence: optionalText(a.Cadence), State: a.State, Note: optionalText(a.Note)})
	}
	for _, l := range p.Limits {
		out.Limits = append(out.Limits, gen.ProposalLimit{Text: l.Text, Setting: l.Setting, Value: optionalText(l.Value), Enforced: l.Enforced, Applies: &l.Applies, Reason: optionalText(l.Reason)})
	}
	for n := range p.Decisions {
		d := &p.Decisions[n]
		g := gen.GoalDecision{Decision: d.Decision, At: d.At, Actor: optionalText(d.Actor), Note: optionalText(d.Note), Cadence: optionalText(d.Cadence)}
		if len(d.Started) > 0 {
			g.Started = &d.Started
			titles := cmpSlice(d.Titles, stepTitles(p.Steps, d.Started))
			g.StartedTitles = &titles
		}
		out.Decisions = append(out.Decisions, g)
	}
	return out
}

func orNone(v []string) []string {
	if v == nil {
		return []string{}
	}
	return v
}

func cmpSlice(a, b []string) []string {
	if len(a) > 0 {
		return a
	}
	return b
}
