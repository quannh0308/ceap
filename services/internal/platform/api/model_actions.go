package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/access"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

const (
	acceptedPrefix = "ACCEPTED#"
	warningDays    = 30
	routeKind      = "route"
	peakGoal       = "Fewer riders caught in forecast traffic peaks"
	warningGoal    = "Less card fraud at risky merchants"
)

// acceptedPlan is a person's Accept of a model-driven plan and the program it became.
type acceptedPlan struct {
	PlanID         string `json:"planId"`
	Kind           string `json:"kind"`
	Email          string `json:"email,omitempty"`
	Program        string `json:"program"`
	ProgramVersion int    `json:"programVersion"`
	By             string `json:"by"`
	At             string `json:"at"`
}

// readProposals reads the model-driven plans the last model run proposed for a version; a version with none reads as
// no plans.
func (s *Server) readProposals(ctx context.Context, family string, version int) (Proposals, error) {
	var out *Proposals
	if err := readBlobInto(ctx, s, proposalPrefix+family, fmt.Sprintf("VERSION#%06d", version), &out); err != nil || out == nil {
		return Proposals{}, err
	}
	return *out, nil
}

func (s *Server) readAccepted(ctx context.Context, family, planID string) (*acceptedPlan, error) {
	var out *acceptedPlan
	err := readBlobInto(ctx, s, acceptedPrefix+family, planID, &out)
	return out, err
}

// modelActions are the family's model-driven actions for the story member's version, top first.
func modelActions(p Proposals) []cube.BusinessAction {
	var out []cube.BusinessAction
	if p.Peak != nil && len(p.Peak.Slots) > 0 {
		a := p.Peak.Action()
		a.Goal = peakGoal
		out = append(out, a)
	}
	if p.Warning != nil && p.Warning.Cards > 0 {
		a := p.Warning.Action()
		a.Goal = warningGoal
		out = append(out, a)
	}
	return out
}

// leadWithModel puts the top model-driven action first on the Suggested actions list; a run that cannot be read
// leaves the list as it is.
func (s *Server) leadWithModel(ctx context.Context, family string, version int, list []cube.BusinessAction) []cube.BusinessAction {
	props, err := s.readProposals(ctx, family, version)
	if err != nil {
		return list
	}
	models := modelActions(props)
	for i := len(models) - 1; i >= 0; i-- {
		list = cube.LeadWith(list, models[i])
	}
	return list
}

// acceptCheck says whether a person can accept a plan: a peak push needs the guidance program's power check to pass,
// and a warning needs at least one card at the code.
func acceptCheck(a cube.BusinessAction, g *cube.Guidance) (can bool, reason string) {
	if a.PriceTest != nil {
		return priceTestCheck(*a.PriceTest, g)
	}
	switch {
	case a.Peak != nil && g == nil:
		return false, "the matched zone pairs are not built, so the push has no held-out zones"
	case a.Peak != nil && g.Refused != "":
		return false, g.Refused
	case a.Peak != nil && !g.Power.Passed:
		return false, "the power check did not pass: " + g.Power.Text
	case a.Warning != nil && a.Warning.Cards == 0:
		return false, "no card paid at this merchant code in the last 30 days of data"
	}
	return true, ""
}

// addAccept says on each model-driven action whether a person can accept it, and who did.
func (s *Server) addAccept(ctx context.Context, family string, g *cube.Guidance, actions []cube.BusinessAction, out []gen.BusinessAction) error {
	for i := range out {
		if i >= len(actions) || (actions[i].Peak == nil && actions[i].Warning == nil && actions[i].PriceTest == nil) {
			continue
		}
		can, why := acceptCheck(actions[i], g)
		acc := gen.ActionAccept{Can: can, Reason: optionalText(why)}
		done, err := s.readAccepted(ctx, family, actions[i].ID)
		if err != nil {
			return err
		}
		if done != nil {
			at, _ := time.Parse(time.RFC3339, done.At)
			acc.AcceptedBy, acc.AcceptedAt, acc.Program, acc.ProgramVersion = optionalText(cmpOr(done.Email, done.By)), &at, optionalText(done.Program), &done.ProgramVersion
			state := "accepted"
			if p := out[i].Peak; p != nil {
				p.State = state
			}
			if w := out[i].Warning; w != nil {
				w.State = state
			}
		}
		out[i].Accept = &acc
	}
	return nil
}

var errNoPlan = errors.New("no model-driven plan with this id for the shown version")

// AcceptModelAction turns a proposed peak push or merchant warning into a program after a person with the approve
// right accepts it. The Accept sends nothing: each run of the program waits for a person's approval and then sends
// through the route set on the program, and a program with no route sends nothing.
func (s *Server) AcceptModelAction(ctx context.Context, req gen.AcceptModelActionRequestObject) (gen.AcceptModelActionResponseObject, error) {
	f, _, err := s.loadFamily(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	if s.deps.Home.Blobs == nil {
		return nil, ErrBriefStoreMissing
	}
	person, err := s.checkAppApprover(ctx)
	if err != nil {
		return nil, err
	}
	p, action, refused, err := s.findPlan(ctx, f, req.PlanId)
	if err != nil || refused != nil {
		return refused, err
	}
	created, kind, err := s.publishPlan(ctx, f, p, *action)
	if err != nil {
		return nil, err
	}
	if err := s.claimProgram(ctx, f.ID, created.ID); err != nil {
		return nil, err
	}
	now := s.deps.Now().UTC()
	if err := s.recordAccept(ctx, f.ID, person, acceptedPlan{PlanID: action.ID, Kind: kind, Program: created.ID, ProgramVersion: created.Version,
		By: person, Email: readPersonEmail(ctx), At: now.Format(time.RFC3339)}, now); err != nil {
		return nil, err
	}
	routeSet := s.routeSet(ctx, created.ID)
	return gen.AcceptModelAction200JSONResponse{PlanId: action.ID, Kind: kind, Program: created.ID, ProgramVersion: created.Version,
		Sent: false, RouteSet: &routeSet, Text: acceptWords(created, routeSet), AcceptedBy: optionalText(cmpOr(readPersonEmail(ctx), person)), AcceptedAt: &now}, nil
}

// findPlan finds a plan of the shown version that a person can accept, or the answer that refuses it.
func (s *Server) findPlan(ctx context.Context, f home.Family, planID string) (p cube.Plan, action *cube.BusinessAction, refused gen.AcceptModelActionResponseObject, err error) {
	qs, p, reason, err := s.familyAsked(ctx, f)
	if err != nil || reason != "" {
		return p, nil, conflict("not_ready", reason), err
	}
	props, err := s.readProposals(ctx, f.ID, p.Version)
	if err != nil {
		return p, nil, nil, err
	}
	models := modelActions(props)
	for i := range models {
		if models[i].ID == planID {
			action = &models[i]
		}
	}
	if action == nil {
		action = priceTestAction(qs, f, p, planID)
	}
	if action == nil {
		return p, nil, gen.AcceptModelAction404JSONResponse{NotFoundJSONResponse: gen.NotFoundJSONResponse{Code: "not_found", Message: errNoPlan.Error()}}, nil
	}
	if can, why := acceptCheck(*action, qs.Guidance); !can {
		return p, nil, conflict("not_acceptable", why), nil
	}
	if why, err := s.feeGate(ctx, f.ID, *action); err != nil || why != "" {
		return p, nil, conflict("not_acceptable", why), err
	}
	return p, action, nil, nil
}

// publishPlan stores the plan's program as the next version, the way a program a person writes is stored.
func (s *Server) publishPlan(ctx context.Context, f home.Family, p cube.Plan, action cube.BusinessAction) (program.Version, string, error) {
	b, kind, err := s.planBundle(ctx, f, p, action)
	if err == nil {
		b, err = program.Titled(b, action.Title)
	}
	if err != nil {
		return program.Version{}, "", err
	}
	if problems, _ := program.ValidateRules(b); len(problems) > 0 {
		return program.Version{}, "", fmt.Errorf("the %s program fails its rules: %s %s", kind, problems[0].Path, problems[0].Message)
	}
	if err := checkProgramReads(ctx, access.ReachOf(ctx), b.SpecYAML, b.GapsSQL); err != nil {
		return program.Version{}, "", err
	}
	apps, pending := s.buildInstalledApps(ctx)
	created, err := program.CreateProgram(ctx, s.deps.Programs, s.buildDatasetReader(),
		program.Submission{SpecYAML: b.SpecYAML, GapsSQL: b.GapsSQL, Actor: s.deps.Actor(ctx), Stage: s.cfg.Stage, Now: s.deps.Now(), Apps: apps})
	if err != nil {
		return program.Version{}, "", err
	}
	if err := s.enableOnCreate(ctx, created, pending); err != nil {
		return program.Version{}, "", err
	}
	return created.Version, kind, s.syncSchedule(ctx, created.Version)
}

// claimProgram puts the accepted plan's program in the family's unit, so the people who read the family see it.
func (s *Server) claimProgram(ctx context.Context, family, programID string) error {
	d := s.deps.Imports
	if d.Claims == nil || d.Owners == nil {
		return nil
	}
	unit, err := org.UnitOf(ctx, d.Owners, "dataset", family)
	if err != nil {
		return err
	}
	err = d.Claims.PutOwner(ctx, org.Owner{Kind: "program", ID: programID, Unit: unit, At: s.deps.Now().UTC()})
	if errors.Is(err, org.ErrExists) {
		return nil
	}
	return err
}

func (s *Server) recordAccept(ctx context.Context, family, person string, rec acceptedPlan, now time.Time) error {
	body, err := json.Marshal(rec)
	if err != nil {
		return fmt.Errorf("encode the accept of %s: %w", rec.PlanID, err)
	}
	if err := s.deps.Home.Blobs.PutBlob(ctx, acceptedPrefix+family, rec.PlanID, body, now); err != nil {
		return err
	}
	if s.deps.Audit == nil {
		return nil
	}
	return s.writeAudit(ctx, person, "accept_model_action", family+"/"+rec.PlanID)
}

func conflict(code, message string) gen.AcceptModelAction409JSONResponse {
	return gen.AcceptModelAction409JSONResponse{ConflictJSONResponse: gen.ConflictJSONResponse{Code: code, Message: message}}
}

// acceptText says what the Accept did and that nothing left CEAP.
func acceptText(programID string, routeSet bool) string {
	if routeSet {
		return "Accepted. It is now program " + programID + ". Nothing was sent yet: each run sends the plan through your route once a person approves the run."
	}
	return "Accepted. It is now program " + programID + ". Nothing was sent: no route is set for it. Set your route on the program page; each run then waits for a person's approval."
}

// routeSet is whether the program has a working route; a route that cannot be read counts as none.
func (s *Server) routeSet(ctx context.Context, programID string) bool {
	if s.deps.Ask.Configs == nil {
		return false
	}
	cfg, err := s.deps.Ask.Configs.GetExecutorConfig(ctx, programID, routeKind)
	return err == nil && cfg.Route != nil && cfg.Route.Enabled
}

// planBundle builds the program of an accepted plan.
func (s *Server) planBundle(ctx context.Context, f home.Family, p cube.Plan, a cube.BusinessAction) (program.Bundle, string, error) {
	if pp := a.Peak; pp != nil {
		b, err := program.PeakPushBundle(peakPlan(p, pp))
		return b, pp.Kind, err
	}
	if a.PriceTest != nil {
		fee, err := s.peakFee(ctx, f.ID)
		if err != nil {
			return program.Bundle{}, "", err
		}
		b, err := program.PriceTestBundle(priceTestPlan(p, a, s.deps.Actor(ctx), fee != nil))
		return b, cube.KindPriceTest, err
	}
	w := a.Warning
	pick, err := s.PickFinders(ctx, CubePlanEvent{ID: p.Dataset, Version: p.Version})
	if err != nil {
		return program.Bundle{}, "", err
	}
	if pick.Entity == "" || pick.Code == "" || p.Time == "" || p.Outcome == "" {
		return program.Bundle{}, "", &dataset.FieldError{Field: "warning", Reason: "the card, merchant code, time and label columns of " + f.ID + " are not known"}
	}
	b, err := program.WarningBundle(program.WarningPlan{Dataset: p.Dataset, Card: pick.Entity, MCCColumn: pick.Code, Time: p.Time, Label: p.Outcome,
		MCC: w.MCC, PlanID: w.PlanID, Message: w.Message, Days: warningDays})
	return b, w.Kind, err
}

// peakPlan is the program input of a peak push: each slot's zone, its held-out pair zone, the hour, the send time and
// the text with its fee line when the owner's policy covers it.
func peakPlan(p cube.Plan, pp *cube.PeakPush) program.PeakPushPlan {
	out := program.PeakPushPlan{Dataset: p.Dataset, Place: p.Place, PlanID: pp.PlanID}
	for i := range pp.Slots {
		slot := &pp.Slots[i]
		text := strings.TrimSpace(slot.Text + " " + slot.FeeLine)
		out.Slots = append(out.Slots, program.PushSlot{Zone: slot.Zone, Held: slot.Held, At: slot.At.UTC().Format(time.RFC3339), SendAt: slot.SendAt.UTC().Format(time.RFC3339), Text: text})
	}
	return out
}

// priceTestCheck holds a price test to its gates before a person can accept it: matched pairs with a passed power check,
// past evidence with strength labels and the hours to test.
func priceTestCheck(c cube.PriceTestCard, g *cube.Guidance) (can bool, reason string) {
	switch {
	case g == nil || len(g.Pairs) == 0:
		return false, "the matched zone pairs are not built, so the price test has no held-out zones"
	case g.Refused != "":
		return false, g.Refused
	case !g.Power.Passed:
		return false, "the power check did not pass: " + g.Power.Text
	case len(c.Evidence) == 0:
		return false, "the price test has no past evidence with a strength label"
	case len(c.Hours) == 0:
		return false, "the hours of the price test are not known"
	}
	return true, ""
}

// priceTestAction is the family's price test action with this id, with the matched pairs it tests on; none is nil.
func priceTestAction(qs cube.Questions, f home.Family, p cube.Plan, planID string) *cube.BusinessAction {
	list := cube.BusinessActions(qs, cube.CheckAsk(f.Table(p.Dataset), p.Shape))
	for i := range list {
		if a := &list[i]; a.PriceTest != nil && a.ID == planID {
			a.Guidance = qs.Guidance
			return a
		}
	}
	return nil
}

// feeGate refuses a price test in route mode while the owner has set no fee policy; a letter needs none.
func (s *Server) feeGate(ctx context.Context, family string, a cube.BusinessAction) (string, error) {
	if a.PriceTest == nil || a.PriceTest.Mode != program.PriceTestRoute {
		return "", nil
	}
	fee, err := s.peakFee(ctx, family)
	if err != nil || fee != nil {
		return "", err
	}
	return program.NoFeePolicy, nil
}

// priceTestPlan is the program input of an accepted price test: its card, the matched pairs and power check it tests
// on, and the person who accepted it.
func priceTestPlan(p cube.Plan, a cube.BusinessAction, by string, fee bool) program.PriceTestPlan {
	c, g := a.PriceTest, a.Guidance
	out := program.PriceTestPlan{Dataset: p.Dataset, Place: p.Place, PlanID: a.ID, Mode: c.Mode, Practice: cmpOr(c.Practice, a.Lever), PracticeLever: a.Lever,
		Setter: c.Setter, Change: c.Change, Hours: c.Hours, Evidence: c.Evidence, AcceptedBy: by, FeePolicy: fee}
	if g == nil {
		return out
	}
	out.Power = program.PowerCheck{Passed: g.Power.Passed, MDEPct: g.Power.MDEPct, Weeks: g.Power.Duration, Text: g.Power.Text}
	for _, pair := range g.Pairs {
		out.Treated, out.Held = append(out.Treated, pair.Treated), append(out.Held, pair.Held)
	}
	return out
}

// acceptWords says what the Accept did; a price test letter also carries the letter, which the owner sends.
func acceptWords(created program.Version, routeSet bool) string {
	b, problems := program.ParseBundle([]byte(created.SpecYAML), []byte(created.GapsSQL))
	if len(problems) == 0 && len(b.Spec.Actions) == 1 && b.Spec.Actions[0].Kind == program.KindPriceTest && b.Spec.Actions[0].Mode == program.PriceTestLetter {
		if letter, err := program.RenderLetter(b.Spec.Actions[0]); err == nil {
			return "Accepted. It is now program " + created.ID + ". CEAP sends nothing and runs nothing: send this letter yourself.\n\n" + letter
		}
	}
	return acceptText(created.ID, routeSet)
}
