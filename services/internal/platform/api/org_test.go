package api

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/platform/org/orgtest"
)

type personKey struct{}

func asPerson(sub string) context.Context {
	return context.WithValue(context.Background(), personKey{}, sub)
}

func orgServer(m *orgtest.Mem) *Server {
	mg := &org.Manager{Store: m, Resolver: org.NewResolver(m, nil), Now: time.Now}
	person := func(ctx context.Context) string { s, _ := ctx.Value(personKey{}).(string); return s }
	return NewServer(config.Config{Stage: "dev"}, Deps{Org: mg, Person: person})
}

func TestOrgRoutesListAddMoveAndMembers(t *testing.T) {
	m := orgtest.Example()
	m.Give("linh", org.RootUnit, org.Admin)
	m.People["tuan"] = org.Person{Sub: "tuan", Email: "tuan@example.com"}
	s, ctx := orgServer(m), asPerson("linh")
	list, err := s.ListUnits(ctx, gen.ListUnitsRequestObject{})
	units := list.(gen.ListUnits200JSONResponse)
	if err != nil || len(units.Items) != 6 || units.Org.Name != "Example Group" || *units.Items[0].Role != gen.Admin || *units.Items[0].MemberCount != 1 {
		t.Fatalf("list: %+v %v", list, err)
	}
	created, err := s.CreateUnit(ctx, gen.CreateUnitRequestObject{Body: &gen.UnitInput{Parent: "u_care", Name: "Returns", Kind: "branch"}})
	if err != nil || created.(gen.CreateUnit201JSONResponse).Id != "u_returns" {
		t.Fatalf("create: %+v %v", created, err)
	}
	name := "Returns desk"
	if _, err := s.UpdateUnit(ctx, gen.UpdateUnitRequestObject{Id: "u_returns", Body: &gen.UnitUpdate{Name: &name}}); err != nil {
		t.Fatal(err)
	}
	moved, err := s.MoveUnit(ctx, gen.MoveUnitRequestObject{Id: "u_returns", Body: &gen.UnitMove{Parent: "u_orders"}})
	if err != nil || len(moved.(gen.MoveUnit200JSONResponse).Path) != 4 {
		t.Fatalf("move: %+v %v", moved, err)
	}
	if _, err := s.PutUnitMember(ctx, gen.PutUnitMemberRequestObject{Id: "u_orders", Sub: "tuan", Body: &gen.MemberInput{Role: gen.Scientist}}); err != nil {
		t.Fatal(err)
	}
	members, err := s.ListUnitMembers(ctx, gen.ListUnitMembersRequestObject{Id: "u_orders"})
	got := members.(gen.ListUnitMembers200JSONResponse)
	if err != nil || len(got.Items) != 2 || !got.Items[0].Inherited || got.Items[1].Role != gen.Scientist || len(got.People) != 2 || !got.CanAdminister {
		t.Fatalf("members: %+v %v", members, err)
	}
	if _, err := s.DeleteUnitMember(ctx, gen.DeleteUnitMemberRequestObject{Id: "u_orders", Sub: "tuan"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DeleteUnit(ctx, gen.DeleteUnitRequestObject{Id: "u_returns"}); err != nil {
		t.Fatal(err)
	}
	one, err := s.GetUnit(ctx, gen.GetUnitRequestObject{Id: "u_fraud"})
	if err != nil || one.(gen.GetUnit200JSONResponse).Name != "Fraud" {
		t.Fatalf("get: %+v %v", one, err)
	}
}

func TestOrgRoutesForATeamMemberAndTheSwitch(t *testing.T) {
	m := orgtest.Example()
	m.Give("linh", org.RootUnit, org.Admin)
	m.Give("mai", "u_care", org.Approver)
	s := orgServer(m)
	me, err := s.ListMyUnits(asPerson("mai"), gen.ListMyUnitsRequestObject{})
	mine := me.(gen.ListMyUnits200JSONResponse)
	if err != nil || len(mine.Roles) != 1 || len(mine.Units) != 3 || mine.Units[0].InReach || mine.Units[0].MemberCount != nil || mine.Org == nil {
		t.Fatalf("me: %+v %v", me, err)
	}
	if _, err := s.GetUnit(asPerson("mai"), gen.GetUnitRequestObject{Id: "u_fraud"}); status(err) != http.StatusNotFound {
		t.Fatalf("sibling: %v", err)
	}
	if _, err := s.PutEnforce(asPerson("mai"), gen.PutEnforceRequestObject{Body: &gen.Enforce{Mode: gen.On}}); status(err) != http.StatusForbidden {
		t.Fatalf("switch by a team approver: %v", err)
	}
	if _, err := s.PutEnforce(asPerson("linh"), gen.PutEnforceRequestObject{Body: &gen.Enforce{Mode: "maybe"}}); status(err) != http.StatusBadRequest {
		t.Fatalf("bad mode: %v", err)
	}
	if _, err := s.PutEnforce(asPerson("linh"), gen.PutEnforceRequestObject{Body: &gen.Enforce{Mode: gen.Log}}); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetEnforce(asPerson("linh"), gen.GetEnforceRequestObject{})
	if err != nil || got.(gen.GetEnforce200JSONResponse).Mode != gen.Log {
		t.Fatalf("mode: %+v %v", got, err)
	}
	if _, err := s.PutUnitMember(asPerson("linh"), gen.PutUnitMemberRequestObject{Id: "u_care", Sub: "mai", Body: &gen.MemberInput{Role: "boss"}}); status(err) != http.StatusBadRequest {
		t.Fatalf("bad role: %v", err)
	}
}

func status(err error) int {
	if err == nil {
		return 0
	}
	code, _ := MapError(err)
	return code
}

func TestOrgErrorsMapToCodes(t *testing.T) {
	cases := []struct {
		err    error
		status int
		code   string
	}{
		{org.ErrNotSetUp, http.StatusConflict, "org_not_set_up"},
		{ErrOrgOff, http.StatusConflict, "org_not_set_up"},
		{org.ErrNameTaken, http.StatusConflict, "name_taken"},
		{org.ErrNotEmpty, http.StatusConflict, "unit_not_empty"},
		{org.ErrConflict, http.StatusConflict, "tree_changed"},
		{org.ErrLastAdmin, http.StatusConflict, "last_admin"},
		{org.ErrMoveTooLarge, http.StatusConflict, "move_too_large"},
		{org.ErrTooDeep, http.StatusBadRequest, "too_deep"},
		{org.ErrNoPerson, http.StatusUnauthorized, "unauthorized"},
		{org.ErrNotFound, http.StatusNotFound, "not_found"},
		{&org.ForbiddenError{Need: org.Approve, Unit: "u_care", UnitName: "Customer care"}, http.StatusForbidden, "forbidden"},
	}
	for _, c := range cases {
		got, body := MapError(c.err)
		if got != c.status || body.Code != c.code {
			t.Errorf("%v: %d %s", c.err, got, body.Code)
		}
	}
	if _, body := MapError(&org.ForbiddenError{Need: org.Approve, UnitName: "Customer care"}); body.Message != "needs approve on Customer care" {
		t.Fatal(body.Message)
	}
	s := NewServer(config.Config{}, Deps{})
	if _, err := s.ListUnits(context.Background(), gen.ListUnitsRequestObject{}); !errors.Is(err, ErrOrgOff) {
		t.Fatal(err)
	}
}
