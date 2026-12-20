package api

import (
	"context"

	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

// stateBusiness is the one reader of where each business action stands: a person's Accept, a started guidance test,
// and whether the data still gets new rows. Actions, Proposals, Pipeline and the picture all read it, so they agree.
// On data that gets no new rows every plan is a worked example, and a started test is never shown as started.
func (s *Server) stateBusiness(ctx context.Context, f home.Family, p cube.Plan, qs cube.Questions) ([]gen.BusinessAction, cube.AskCheck, cube.Feed, error) {
	ask := cube.CheckAsk(f.Table(p.Dataset), p.Shape)
	list := s.leadWithModel(ctx, f.ID, p.Version, cube.BusinessActions(qs, ask))
	out := []gen.BusinessAction{}
	if err := convertJSON(list, &out); err != nil {
		return nil, ask, cube.Feed{}, err
	}
	if err := s.addAccept(ctx, f.ID, qs.Guidance, list, out); err != nil {
		return nil, ask, cube.Feed{}, err
	}
	feed := cube.ReadFeed(f.Table(p.Dataset), p, s.deps.Now())
	t, err := s.readGuidanceTest(ctx, f)
	if err != nil {
		return nil, ask, feed, err
	}
	example := feed.Example(p.Shape)
	for i := range out {
		a := &out[i]
		if a.Guidance != nil && t != nil && feed.Live {
			g := convertGuidanceTest(*t, p.Version)
			a.Test = &g
		}
		if example != "" {
			a.Example = optionalText(example)
			if a.Guidance != nil {
				a.Guidance.Refused = optionalText(cmpOr(derefText(a.Guidance.Refused), feed.Refusal()))
			}
		}
		state := businessState(a, example)
		a.State = &state
	}
	return out, ask, feed, nil
}

func businessState(a *gen.BusinessAction, example string) string {
	switch {
	case a.Accept != nil && a.Accept.AcceptedBy != nil:
		return home.StateAccepted
	case a.Test != nil:
		return a.Test.State
	case example != "":
		return home.StateExample
	}
	return home.StateSuggested
}

// tallyAll counts the data actions and the business actions together.
func tallyAll(actions []home.Action, business []gen.BusinessAction, feed cube.Feed) home.Tally {
	t := home.TallyActions(actions)
	for i := range business {
		t.Add(derefText(business[i].State))
	}
	t.Stopped = feed.Stopped()
	return t
}

func convertTally(t home.Tally) *gen.ActionTally {
	return &gen.ActionTally{Accepted: t.Accepted, Testing: t.Testing, Waiting: t.Waiting, Example: t.Example, Person: t.Person, Running: t.Running,
		Blocked: t.Blocked, Text: t.Text()}
}

// familyTally reads the stored questions of a family and counts its actions; a family with no stored questions
// counts its data actions alone. It never starts the question engine.
func (s *Server) familyTally(ctx context.Context, f home.Family, actions []home.Action) (home.Tally, error) {
	if s.deps.Home.Blobs == nil {
		return home.TallyActions(actions), nil
	}
	p, ok, err := s.storyMember(ctx, f)
	if err != nil || !ok {
		return home.TallyActions(actions), err
	}
	qs, err := s.readStoredQuestions(ctx, f, p)
	if err != nil || qs == nil {
		return home.TallyActions(actions), err
	}
	business, _, feed, err := s.stateBusiness(ctx, f, p, *qs)
	if err != nil {
		return home.Tally{}, err
	}
	return tallyAll(actions, business, feed), nil
}

// readStoredQuestions reads the stored run of a family's story member for its role, or nil when there is none.
func (s *Server) readStoredQuestions(ctx context.Context, f home.Family, p cube.Plan) (*cube.Questions, error) {
	picked, err := s.readRole(ctx, f.ID)
	if err != nil {
		return nil, err
	}
	role, _ := cube.PickRole(p.Shape, picked)
	var qs *cube.Questions
	pk, sk := askedKey(p, role.ID)
	err = readBlobInto(ctx, s, pk, sk, &qs)
	return qs, err
}
