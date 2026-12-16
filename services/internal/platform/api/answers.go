package api

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"html/template"
	"net/http"

	"github.com/quannh0308/ceap/services/internal/act/result"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

var answerPage = template.Must(template.New("answer").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>Your answer</title></head>
<body><main>
<h1>What is the {{.Field}} for {{.Subject}}?</h1>
<form method="post" action="/results">
<input type="hidden" name="token" value="{{.Token}}"><input type="hidden" name="kind" value="answer">
<label for="answer">Your answer</label> <input id="answer" name="answer" required maxlength="1000">
<button type="submit">Send</button>
</form>
<form method="post" action="/results">
<input type="hidden" name="token" value="{{.Token}}"><input type="hidden" name="kind" value="opt_out">
<label><input type="radio" name="scope" value="program" checked> No more questions from this program</label>
<label><input type="radio" name="scope" value="all"> No more questions at all</label>
<button type="submit">Stop</button>
</form>
</main></body></html>
`))

type answerView struct {
	Token, Subject, Field string
}

func (s *Server) buildResultDeps() result.Deps {
	deps := s.deps.Results
	deps.Now = s.deps.Now
	return deps
}

func (s *Server) GetAnswerPage(ctx context.Context, req gen.GetAnswerPageRequestObject) (gen.GetAnswerPageResponseObject, error) {
	deps := s.buildResultDeps()
	claims, err := result.VerifyToken(deps.Key, req.Params.Token, deps.Now())
	if err != nil {
		return nil, err
	}
	a, err := deps.Actions.GetAction(ctx, claims.RunID, claims.ActionID)
	if errors.Is(err, store.ErrActionNotFound) {
		return nil, fmt.Errorf("token for action %s: %w", claims.ActionID, result.ErrInvalidToken)
	}
	if err != nil {
		return nil, err
	}
	var page bytes.Buffer
	if err := answerPage.Execute(&page, answerView{Token: req.Params.Token, Subject: a.Subject, Field: a.Field}); err != nil {
		return nil, fmt.Errorf("render the answer page: %w", err)
	}
	return gen.GetAnswerPage200TexthtmlResponse{Body: &page, ContentLength: int64(page.Len())}, nil
}

func readSubmission(req gen.PostResultsRequestObject) (result.Input, error) {
	body := req.JSONBody
	if body == nil {
		body = req.FormdataBody
	}
	if body == nil {
		return result.Input{}, fmt.Errorf("the body is required: %w", result.ErrBadResult)
	}
	in := result.Input{Token: body.Token, Kind: string(body.Kind), Answer: readText(body.Answer)}
	if body.Scope != nil {
		in.Scope = string(*body.Scope)
	}
	return in, nil
}

func (s *Server) PostResults(ctx context.Context, req gen.PostResultsRequestObject) (gen.PostResultsResponseObject, error) {
	in, err := readSubmission(req)
	if err != nil {
		return nil, err
	}
	if in.Kind == KindDataRequest {
		return s.captureDataRequest(ctx, in)
	}
	out, err := result.CaptureResult(ctx, s.buildResultDeps(), in)
	if err != nil {
		return nil, err
	}
	return gen.PostResults201JSONResponse{ResultId: out.ResultID, ActionId: out.ActionID}, nil
}

func mapResultError(err error, body gen.Error) (int, gen.Error, bool) {
	switch {
	case errors.Is(err, result.ErrTokenExpired):
		body.Code = "token_expired"
		return http.StatusGone, body, true
	case errors.Is(err, result.ErrInvalidToken):
		body.Code, body.Message = "invalid_token", "the answer token is not valid"
		return http.StatusUnauthorized, body, true
	case errors.Is(err, store.ErrAlreadyAnswered):
		body.Code = "already_answered"
		return http.StatusConflict, body, true
	case errors.Is(err, result.ErrBadResult):
		body.Code = "invalid_result"
		return http.StatusBadRequest, body, true
	}
	return 0, body, false
}
