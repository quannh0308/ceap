package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/awslabs/aws-lambda-go-api-proxy/core"

	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/obs"
	"github.com/quannh0308/ceap/services/internal/platform/org"
)

var ErrOrgOff = errors.New("units and roles are not set up on this stage")

func (s *Server) orgManager() (*org.Manager, error) {
	if s.deps.Org == nil {
		return nil, ErrOrgOff
	}
	return s.deps.Org, nil
}

func readPersonEmail(ctx context.Context) string {
	rc, ok := core.GetAPIGatewayV2ContextFromContext(ctx)
	if !ok || rc.Authorizer == nil || rc.Authorizer.JWT == nil {
		return ""
	}
	return rc.Authorizer.JWT.Claims["email"]
}

func convertOrg(o org.Org) gen.Org {
	out := gen.Org{Id: o.ID, Name: o.Name, Root: o.Root, Created: o.Created}
	if o.HashKey != "" {
		out.HashKey = &o.HashKey
	}
	return out
}

func convertUnit(v org.UnitView) gen.Unit {
	out := gen.Unit{Id: v.ID, Name: v.Name, Kind: v.Kind, Path: append([]string{}, v.Path...), Depth: v.Depth(), InReach: v.InReach}
	if v.Parent != "" {
		out.Parent = &v.Parent
	}
	if !v.InReach {
		return out
	}
	if ch := v.Channel(); ch != nil {
		out.Channel = &ch.Kind
	}
	out.MemberCount = &v.Members
	if v.Grip != nil {
		role, from := gen.Role(v.Grip.Role), v.Grip.From.ID
		out.Role, out.RoleFrom = &role, &from
	}
	return out
}

func convertMember(v org.MemberView) gen.Member {
	out := gen.Member{Sub: v.Sub, Unit: v.Unit, UnitName: v.UnitName, Role: gen.Role(v.Role), Inherited: v.Inherited}
	if v.Email != "" {
		out.Email = &v.Email
	}
	if v.By != "" {
		out.By = &v.By
	}
	if !v.At.IsZero() {
		at := v.At
		out.At = &at
	}
	return out
}

func (s *Server) ListUnits(ctx context.Context, _ gen.ListUnitsRequestObject) (gen.ListUnitsResponseObject, error) {
	m, err := s.orgManager()
	if err != nil {
		return nil, err
	}
	o, views, err := m.Units(ctx, s.deps.Person(ctx))
	if err != nil {
		return nil, err
	}
	out := gen.UnitList{Org: convertOrg(o), Items: make([]gen.Unit, 0, len(views))}
	for i := range views {
		out.Items = append(out.Items, convertUnit(views[i]))
	}
	return gen.ListUnits200JSONResponse(out), nil
}

func (s *Server) GetUnit(ctx context.Context, req gen.GetUnitRequestObject) (gen.GetUnitResponseObject, error) {
	m, err := s.orgManager()
	if err != nil {
		return nil, err
	}
	v, err := m.Unit(ctx, s.deps.Person(ctx), req.Id)
	if err != nil {
		return nil, err
	}
	return gen.GetUnit200JSONResponse(convertUnit(v)), nil
}

func (s *Server) CreateUnit(ctx context.Context, req gen.CreateUnitRequestObject) (gen.CreateUnitResponseObject, error) {
	m, err := s.orgManager()
	if err != nil {
		return nil, err
	}
	u, err := m.AddUnit(ctx, s.deps.Person(ctx), req.Body.Parent, req.Body.Name, req.Body.Kind)
	if err != nil {
		return nil, err
	}
	return gen.CreateUnit201JSONResponse(convertUnit(org.UnitView{Unit: u, InReach: true})), nil
}

func (s *Server) UpdateUnit(ctx context.Context, req gen.UpdateUnitRequestObject) (gen.UpdateUnitResponseObject, error) {
	m, err := s.orgManager()
	if err != nil {
		return nil, err
	}
	u, err := m.RenameUnit(ctx, s.deps.Person(ctx), req.Id, derefText(req.Body.Name), derefText(req.Body.Kind))
	if err != nil {
		return nil, err
	}
	return gen.UpdateUnit200JSONResponse(convertUnit(org.UnitView{Unit: u, InReach: true})), nil
}

func (s *Server) DeleteUnit(ctx context.Context, req gen.DeleteUnitRequestObject) (gen.DeleteUnitResponseObject, error) {
	m, err := s.orgManager()
	if err != nil {
		return nil, err
	}
	if err := m.RemoveUnit(ctx, s.deps.Person(ctx), req.Id); err != nil {
		return nil, err
	}
	return gen.DeleteUnit204Response{}, nil
}

func (s *Server) MoveUnit(ctx context.Context, req gen.MoveUnitRequestObject) (gen.MoveUnitResponseObject, error) {
	m, err := s.orgManager()
	if err != nil {
		return nil, err
	}
	u, err := m.MoveUnit(ctx, s.deps.Person(ctx), req.Id, req.Body.Parent)
	if err != nil {
		return nil, err
	}
	return gen.MoveUnit200JSONResponse(convertUnit(org.UnitView{Unit: u, InReach: true})), nil
}

func (s *Server) ListUnitMembers(ctx context.Context, req gen.ListUnitMembersRequestObject) (gen.ListUnitMembersResponseObject, error) {
	m, err := s.orgManager()
	if err != nil {
		return nil, err
	}
	list, err := m.Members(ctx, s.deps.Person(ctx), req.Id)
	if err != nil {
		return nil, err
	}
	out := gen.MemberList{Unit: convertUnit(list.Unit), Items: []gen.Member{}, People: []gen.Person{}, CanAdminister: list.CanAdminister}
	for i := range list.Items {
		out.Items = append(out.Items, convertMember(list.Items[i]))
	}
	for _, p := range list.People {
		out.People = append(out.People, gen.Person{Sub: p.Sub, Email: optional(p.Email)})
	}
	return gen.ListUnitMembers200JSONResponse(out), nil
}

func (s *Server) PutUnitMember(ctx context.Context, req gen.PutUnitMemberRequestObject) (gen.PutUnitMemberResponseObject, error) {
	m, err := s.orgManager()
	if err != nil {
		return nil, err
	}
	role, ok := org.ParseRole(string(req.Body.Role))
	if !ok {
		return nil, &org.FieldError{Field: "role", Reason: "is not a role"}
	}
	mb, err := m.SetMember(ctx, s.deps.Person(ctx), req.Id, req.Sub, role)
	if err != nil {
		return nil, err
	}
	return gen.PutUnitMember200JSONResponse(convertMember(mb)), nil
}

func (s *Server) DeleteUnitMember(ctx context.Context, req gen.DeleteUnitMemberRequestObject) (gen.DeleteUnitMemberResponseObject, error) {
	m, err := s.orgManager()
	if err != nil {
		return nil, err
	}
	if err := m.RemoveMember(ctx, s.deps.Person(ctx), req.Id, req.Sub); err != nil {
		return nil, err
	}
	return gen.DeleteUnitMember204Response{}, nil
}

func (s *Server) ListMyUnits(ctx context.Context, _ gen.ListMyUnitsRequestObject) (gen.ListMyUnitsResponseObject, error) {
	m, err := s.orgManager()
	if err != nil {
		return nil, err
	}
	me := org.Person{Sub: s.deps.Person(ctx), Email: readPersonEmail(ctx)}
	roles, views, o, err := m.Me(ctx, me)
	if err != nil {
		return nil, err
	}
	out := gen.MyUnits{Person: gen.Person{Sub: me.Sub, Email: optional(me.Email)}, Roles: []gen.Member{}, Units: []gen.Unit{}}
	for i := range roles {
		out.Roles = append(out.Roles, convertMember(roles[i]))
	}
	for i := range views {
		out.Units = append(out.Units, convertUnit(views[i]))
	}
	if o != nil {
		converted := convertOrg(*o)
		out.Org = &converted
	}
	return gen.ListMyUnits200JSONResponse(out), nil
}

func (s *Server) GetEnforce(ctx context.Context, _ gen.GetEnforceRequestObject) (gen.GetEnforceResponseObject, error) {
	m, err := s.orgManager()
	if err != nil {
		return nil, err
	}
	mode, err := m.Mode(ctx, s.deps.Person(ctx))
	if err != nil {
		return nil, err
	}
	return gen.GetEnforce200JSONResponse{Mode: gen.EnforceMode(mode), Refusals: s.countRefusals(ctx, mode)}, nil
}

// ShadowCounter counts, per operation, the calls mode on would have refused.
type ShadowCounter interface {
	CountShadowRefusals(ctx context.Context, now time.Time, window time.Duration) ([]obs.ShadowCount, error)
}

const refusalDays = 7

// countRefusals reads the last 7 days of the shadow refusal log; a failed read leaves the count out of the page.
func (s *Server) countRefusals(ctx context.Context, mode org.Mode) *gen.ShadowRefusals {
	if s.deps.Shadow == nil || mode == org.ModeOff {
		return nil
	}
	counts, err := s.deps.Shadow.CountShadowRefusals(ctx, s.deps.Now(), refusalDays*24*time.Hour)
	if err != nil {
		slog.WarnContext(ctx, "shadow refusal count failed", "error", err)
		return nil
	}
	out := &gen.ShadowRefusals{Days: refusalDays, Operations: make([]gen.ShadowCount, 0, len(counts))}
	for _, c := range counts {
		out.Total += c.Count
		out.Operations = append(out.Operations, gen.ShadowCount{Operation: c.Operation, Count: c.Count})
	}
	return out
}

func (s *Server) PutEnforce(ctx context.Context, req gen.PutEnforceRequestObject) (gen.PutEnforceResponseObject, error) {
	m, err := s.orgManager()
	if err != nil {
		return nil, err
	}
	mode, ok := org.ParseMode(string(req.Body.Mode))
	if !ok {
		return nil, &org.FieldError{Field: "mode", Reason: "must be off, log or on"}
	}
	if err := m.SetMode(ctx, s.deps.Person(ctx), mode); err != nil {
		return nil, err
	}
	return gen.PutEnforce200JSONResponse{Mode: gen.EnforceMode(mode)}, nil
}

func mapOrgError(err error, body gen.Error) (int, gen.Error, bool) {
	var field *org.FieldError
	var forbidden *org.ForbiddenError
	var limit *org.LimitError
	switch {
	case errors.As(err, &field):
		body.Code, body.Details = "invalid_request", []any{map[string]string{"field": field.Field, "reason": field.Reason}}
		return http.StatusBadRequest, body, true
	case errors.As(err, &forbidden):
		body.Code, body.Message = "forbidden", forbidden.Error()
		body.Details = []any{map[string]string{"right": string(forbidden.Need), "unit": forbidden.Unit}}
		return http.StatusForbidden, body, true
	case errors.As(err, &limit):
		body.Code, body.Message = "limit_reached", limit.Error()
		body.Details = []any{map[string]any{"kind": limit.Kind, "unit": limit.Unit, "unitName": limit.UnitName, "limit": limit.Limit, "used": limit.Used, "estimate": limit.Estimate}}
		return http.StatusConflict, body, true
	case errors.Is(err, org.ErrNoPerson):
		body.Code = "unauthorized"
		return http.StatusUnauthorized, body, true
	case errors.Is(err, org.ErrNotFound):
		body.Code, body.Message = "not_found", "not found"
		return http.StatusNotFound, body, true
	}
	return mapOrgConflict(err, body)
}

func mapOrgConflict(err error, body gen.Error) (int, gen.Error, bool) {
	codes := []struct {
		err  error
		code string
	}{
		{org.ErrNotSetUp, "org_not_set_up"}, {ErrOrgOff, "org_not_set_up"}, {org.ErrNameTaken, "name_taken"}, {org.ErrNotEmpty, "unit_not_empty"},
		{org.ErrConflict, "tree_changed"}, {org.ErrLastAdmin, "last_admin"}, {org.ErrMoveTooLarge, "move_too_large"}, {org.ErrExists, "id_taken"},
	}
	for _, c := range codes {
		if errors.Is(err, c.err) {
			body.Code = c.code
			return http.StatusConflict, body, true
		}
	}
	if errors.Is(err, org.ErrTooDeep) {
		body.Code = "too_deep"
		return http.StatusBadRequest, body, true
	}
	return 0, body, false
}
