package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
)

func convertToken(t *ApprovalToken) gen.Token {
	return gen.Token{Id: t.ID, ProgramId: t.ProgramID, Tools: t.Tools, UsesLeft: t.UsesLeft, ExpiresAt: t.ExpiresAt, Revoked: t.Revoked, Label: t.Label}
}

func (s *Server) PostTokens(ctx context.Context, req gen.PostTokensRequestObject) (gen.PostTokensResponseObject, error) {
	body := TokenRequest{ProgramID: req.Body.ProgramId, Uses: req.Body.Uses, ExpiresInHours: req.Body.ExpiresInHours}
	for _, tool := range req.Body.Tools {
		body.Tools = append(body.Tools, string(tool))
	}
	if req.Body.Label != nil {
		body.Label = *req.Body.Label
	}
	t, secret, err := IssueToken(ctx, s.deps.Tokens, s.deps.Approvers, body, s.deps.Person(ctx), s.deps.Now())
	if err != nil {
		return nil, err
	}
	out := convertToken(&t)
	return gen.PostTokens201JSONResponse{
		Id: out.Id, ProgramId: out.ProgramId, Tools: out.Tools, UsesLeft: out.UsesLeft, ExpiresAt: out.ExpiresAt,
		Revoked: out.Revoked, Label: out.Label, Secret: secret,
	}, nil
}

func (s *Server) ListTokens(ctx context.Context, _ gen.ListTokensRequestObject) (gen.ListTokensResponseObject, error) {
	tokens, err := s.deps.Tokens.ListTokens(ctx, s.deps.Person(ctx))
	if err != nil {
		return nil, err
	}
	items := make([]gen.Token, 0, len(tokens))
	for i := range tokens {
		items = append(items, convertToken(&tokens[i]))
	}
	return gen.ListTokens200JSONResponse{Items: items}, nil
}

func (s *Server) DeleteToken(ctx context.Context, req gen.DeleteTokenRequestObject) (gen.DeleteTokenResponseObject, error) {
	if err := s.deps.Tokens.RevokeToken(ctx, s.deps.Person(ctx), req.Id); err != nil {
		return nil, err
	}
	return gen.DeleteToken204Response{}, nil
}

func mapTokenError(err error, body gen.Error) (int, gen.Error, bool) {
	switch {
	case errors.Is(err, ErrTokenNotFound):
		body.Code = "not_found"
		return http.StatusNotFound, body, true
	case errors.Is(err, ErrApprovalRequired):
		body.Code = "approval_required"
		return http.StatusForbidden, body, true
	}
	return 0, body, false
}
