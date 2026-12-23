package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/models/brain"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/prove/pin"
	"github.com/quannh0308/ceap/services/internal/understand/home"
	"github.com/quannh0308/ceap/services/internal/understand/need"
)

var ErrActionNotFound = errors.New("suggested action not found")

func (s *Server) suggestActions(ctx context.Context, id string) (home.Facts, []home.Action, error) {
	f, stored, err := s.loadFamily(ctx, id)
	if err != nil {
		return home.Facts{}, nil, err
	}
	x, err := s.collectFacts(ctx, f, stored)
	if err != nil {
		return home.Facts{}, nil, err
	}
	return x, home.SuggestActions(x), nil
}

func (s *Server) ListDatasetActions(ctx context.Context, req gen.ListDatasetActionsRequestObject) (gen.ListDatasetActionsResponseObject, error) {
	x, all, err := s.suggestActions(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	t, err := s.familyTally(ctx, x.Family, all)
	if err != nil {
		return nil, err
	}
	out := gen.DatasetActions{Id: x.Family.ID, Actions: convertActions(all), Tally: convertTally(t)}
	s.recordSurfaceCheck(ctx, x.Family.ID, "actions", "Actions", actionLeaks(out.Actions))
	return gen.ListDatasetActions200JSONResponse(out), nil
}

func (s *Server) StartDatasetAction(ctx context.Context, req gen.StartDatasetActionRequestObject) (gen.StartDatasetActionResponseObject, error) {
	x, all, err := s.suggestActions(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	a, ok := home.FindAction(all, req.ActionId)
	if !ok {
		return nil, fmt.Errorf("start %s on %s: %w", req.ActionId, req.Id, ErrActionNotFound)
	}
	body := gen.StartAction{}
	if req.Body != nil {
		body = *req.Body
	}
	switch a.Kind {
	case home.KindCampaign:
		a, err = s.startCampaign(ctx, x.Family, a, body)
	case home.KindDataRequest:
		a, err = s.startDataRequest(ctx, a)
	case home.KindStatus:
		a, err = s.turnStatusOn(ctx, x, a)
	case home.KindOutcome:
		a, err = s.acceptOutcome(ctx, x.Family, a)
	}
	if err != nil {
		return nil, err
	}
	countPin := ""
	if s.deps.Pins != nil {
		if countPin, err = s.pinActionCount(ctx, s.pinWriter(x.Family), x.Family, a.Title, a.Evidence, float64(a.Count)); err != nil {
			return nil, err
		}
	}
	if err := s.recordStart(ctx, x.Family, a, countPin); err != nil {
		return nil, err
	}
	return gen.StartDatasetAction200JSONResponse(convertAction(a)), nil
}

// acceptOutcome is a person's Accept of a label outcome: the passed first model becomes the champion and scores, else the gated run starts.
func (s *Server) acceptOutcome(ctx context.Context, f home.Family, a home.Action) (home.Action, error) {
	if a.Label == nil || a.State == home.StateBlocked {
		return a, &dataset.FieldError{Field: "actionId", Reason: a.Blocked}
	}
	if s.deps.Home.Blobs == nil || s.deps.Home.Learn == nil {
		return a, ErrBrainJobMissing
	}
	if _, err := brain.Accept(ctx, s.deps.Home.Blobs, s.deps.Home.Learn, f, *a.Label, s.deps.Now().UTC()); err != nil {
		var refused *brain.RefusedError
		if errors.As(err, &refused) {
			return a, &dataset.FieldError{Field: "actionId", Reason: refused.Reason}
		}
		return a, err
	}
	a.State = home.StateRunning
	return a, s.scoreChampions(ctx, f)
}

func (s *Server) startCampaign(ctx context.Context, f home.Family, a home.Action, body gen.StartAction) (home.Action, error) {
	if a.State == home.StateRunning {
		return a, nil
	}
	if _, err := s.deps.Programs.GetLatestProgram(ctx, a.ProgramID); !errors.Is(err, program.ErrProgramNotFound) {
		a.State = home.StateRunning
		return a, err
	}
	cadence, products := "", []string(nil)
	if body.Cadence != nil {
		cadence = *body.Cadence
	}
	if body.Products != nil {
		products = *body.Products
	}
	c, err := home.BuildCampaign(f, a, cadence, products)
	if err != nil {
		return home.Action{}, err
	}
	apps, pending := s.buildInstalledApps(ctx)
	sub := program.Submission{SpecYAML: c.SpecYAML, GapsSQL: c.GapsSQL, Actor: s.deps.Actor(ctx), Stage: s.cfg.Stage, Now: s.deps.Now(), Apps: apps}
	created, err := program.CreateProgram(ctx, s.deps.Programs, s.buildDatasetReader(), sub)
	if err != nil {
		return home.Action{}, err
	}
	if err := s.enableOnCreate(ctx, created, pending); err != nil {
		return home.Action{}, err
	}
	if err := s.syncSchedule(ctx, created.Version); err != nil {
		return home.Action{}, err
	}
	a.State = home.StateRunning
	if cadence != "" {
		a.Cadence = cadence
	}
	return a, nil
}

func (s *Server) startDataRequest(ctx context.Context, a home.Action) (home.Action, error) {
	if a.State == home.StateRunning || a.State == home.StateDone {
		return a, nil
	}
	person, err := s.checkAppApprover(ctx)
	if err != nil {
		return home.Action{}, err
	}
	if s.deps.Needs == nil {
		return home.Action{}, ErrNeedsStoreMissing
	}
	_, needs, err := s.findNeeds(ctx, a.Dataset)
	if err != nil {
		return home.Action{}, err
	}
	n, found := findNeed(needs, a.NeedID)
	if !found {
		what := a.What
		if what == "" {
			what = fmt.Sprintf("%s empty on %s %s", strings.Join(a.Columns, ", "), need.FormatCount(a.Count), a.Unit)
		}
		n = need.Need{ID: a.NeedID, Source: need.SourceMeasured, What: what, Why: a.Why, Rows: a.Count, Status: need.StatusOpen}
		if err := s.deps.Needs.PutNeed(ctx, a.Dataset, n); err != nil {
			return home.Action{}, err
		}
	}
	r, err := s.sendRequest(ctx, a.Dataset, n, nil, person)
	if err != nil {
		return home.Action{}, err
	}
	if err := s.deps.Needs.PutRequest(ctx, a.Dataset, r); err != nil {
		return home.Action{}, err
	}
	if err := s.writeNeedAudit(ctx, person, "need.request."+r.Status, a.Dataset+"/"+n.ID); err != nil {
		return home.Action{}, err
	}
	a.State = home.StateRunning
	return a, nil
}

func findNeed(needs []need.Need, id string) (need.Need, bool) {
	for i := range needs {
		if needs[i].ID == id {
			return needs[i], true
		}
	}
	return need.Need{}, false
}

func mapHomeError(err error, body gen.Error) (int, gen.Error, bool) {
	switch {
	case errors.Is(err, ErrActionNotFound), errors.Is(err, ErrProposalNotFound):
		body.Code = "not_found"
		return http.StatusNotFound, body, true
	case errors.Is(err, home.ErrNotStartable), errors.Is(err, ErrBriefStoreMissing):
		body.Code = "conflict"
		return http.StatusConflict, body, true
	case errors.Is(err, home.ErrBadProduct):
		body.Code = "invalid_request"
		return http.StatusBadRequest, body, true
	case errors.Is(err, pin.ErrNotFound):
		body.Code = "not_found"
		return http.StatusNotFound, body, true
	case errors.Is(err, pin.ErrRefused), errors.Is(err, pin.ErrNotSQL):
		body.Code = "invalid_request"
		return http.StatusBadRequest, body, true
	case errors.Is(err, ErrPinsOff):
		body.Code = "conflict"
		return http.StatusConflict, body, true
	case errors.Is(err, home.ErrBadCustomerRows), errors.Is(err, home.ErrBadProductRows):
		body.Code, body.Message = "query_failed", "the summary query returned rows CEAP cannot read"
		return http.StatusBadGateway, body, true
	}
	return 0, body, false
}
