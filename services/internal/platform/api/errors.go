package api

import (
	"encoding/json"
	"errors"
	"github.com/quannh0308/ceap/services/internal/models/candidate"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/plain"
	"log/slog"
	"net/http"

	"github.com/quannh0308/ceap/services/internal/act/executor/ask"
	"github.com/quannh0308/ceap/services/internal/act/executor/hold"
	"github.com/quannh0308/ceap/services/internal/act/executor/route"
	"github.com/quannh0308/ceap/services/internal/act/gap"
	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/ingest/source"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/llm"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

func mapProgramError(err error, body gen.Error) (int, gen.Error, bool) {
	var problems *program.ProblemsError
	switch {
	case errors.As(err, &problems):
		body.Code = "invalid_program"
		for _, p := range problems.Problems {
			body.Details = append(body.Details, map[string]string{"path": p.Path, "message": p.Message})
		}
		return http.StatusBadRequest, body, true
	case errors.Is(err, program.ErrJobNotAllowed):
		body.Code, body.Message = "job_not_allowed", err.Error()
		return http.StatusUnprocessableEntity, body, true
	case errors.Is(err, program.ErrTooLarge):
		body.Code = "too_large"
		return http.StatusRequestEntityTooLarge, body, true
	case errors.Is(err, program.ErrSchemaNotConfirmed):
		body.Code = "schema_not_confirmed"
		return http.StatusConflict, body, true
	case errors.Is(err, program.ErrVersionConflict):
		body.Code = "version_conflict"
		return http.StatusConflict, body, true
	case errors.Is(err, program.ErrProgramNotFound):
		body.Code = "program_not_found"
		return http.StatusNotFound, body, true
	case errors.Is(err, program.ErrDraftFailed):
		body.Code = "draft_failed"
		return http.StatusBadGateway, body, true
	case errors.Is(err, llm.ErrUnavailable):
		body.Code, body.Message = "llm_unavailable", "the model is throttled or unavailable; try again later"
		return http.StatusServiceUnavailable, body, true
	}
	return 0, body, false
}

func mapRunError(err error, body gen.Error) (int, gen.Error, bool) {
	var busy *gap.InProgressError
	switch {
	case errors.As(err, &busy):
		body.Code = "run_in_progress"
		body.Details = []any{map[string]string{"runId": busy.RunID}}
		return http.StatusConflict, body, true
	case errors.Is(err, gap.ErrApprovalRequiresPerson):
		body.Code, body.Message = "approval_requires_person", "only a person signed in through the user pool may approve a run"
		return http.StatusForbidden, body, true
	case errors.Is(err, gap.ErrNotAnApprover):
		body.Code, body.Message = "not_an_approver", "the program names approvers and the caller is not one of them"
		return http.StatusForbidden, body, true
	case errors.Is(err, store.ErrNotAwaitingApproval):
		body.Code = "not_awaiting_approval"
		return http.StatusConflict, body, true
	case errors.Is(err, store.ErrRunNotFound):
		body.Code = "run_not_found"
		return http.StatusNotFound, body, true
	case errors.Is(err, store.ErrActionNotFound):
		body.Code = "action_not_found"
		return http.StatusNotFound, body, true
	case errors.Is(err, candidate.ErrNotFound):
		body.Code = "candidate_not_found"
		return http.StatusNotFound, body, true
	}
	return 0, body, false
}

func mapAskError(err error, body gen.Error) (int, gen.Error, bool) {
	var field *ask.FieldError
	switch {
	case errors.Is(err, ask.ErrUnknownApprover):
		body.Code = "unknown_approver"
		return http.StatusBadRequest, body, true
	case errors.As(err, &field):
		body.Code = "invalid_request"
		body.Details = []any{map[string]string{"field": field.Field, "reason": field.Reason}}
		return http.StatusBadRequest, body, true
	case errors.Is(err, route.ErrBadRoute), errors.Is(err, hold.ErrBadHold):
		body.Code = "invalid_request"
		return http.StatusBadRequest, body, true
	}
	return 0, body, false
}

func MapError(err error) (int, gen.Error) {
	body := gen.Error{Message: err.Error(), Details: []any{}}
	for _, mapper := range []func(error, gen.Error) (int, gen.Error, bool){mapProgramError, mapRunError, mapAskError, mapResultError, mapModelError, mapTokenError, mapAdminError, mapAppError, mapCheckError, mapNeedError, mapAgentError, mapHomeError, mapOrgError, mapRecipeError} {
		if status, out, ok := mapper(err, body); ok {
			return status, out
		}
	}
	var field *dataset.FieldError
	var state *dataset.StatusError
	switch {
	case errors.As(err, &field):
		body.Code, body.Message = "invalid_request", field.Error()
		body.Details = []any{map[string]string{"field": field.Field, "reason": field.Reason}}
		return http.StatusBadRequest, body
	case errors.Is(err, dataset.ErrNoActor), errors.Is(err, source.ErrNoPerson):
		body.Code = "unauthorized"
		return http.StatusUnauthorized, body
	case errors.Is(err, dataset.ErrNotFound):
		body.Code = "not_found"
		return http.StatusNotFound, body
	case errors.As(err, &state):
		body.Code = "conflict"
		body.Details = []any{map[string]any{"status": string(state.Status), "version": state.Version}}
		return http.StatusConflict, body
	case errors.Is(err, dataset.ErrVersionTaken):
		body.Code = "conflict"
		return http.StatusConflict, body
	case errors.Is(err, dataset.ErrQueryFailed):
		body.Code, body.Message = "query_failed", "the profile query failed"
		return http.StatusBadGateway, body
	default:
		body.Code, body.Message = "internal", "internal error"
		return http.StatusInternalServerError, body
	}
}

func writeError(w http.ResponseWriter, r *http.Request, err error) {
	status, body := MapError(err)
	switch {
	case status >= http.StatusInternalServerError:
		slog.ErrorContext(r.Context(), "request failed", "path", r.URL.Path, "status", status, "error", err)
	case plain.Scrub(body.Message) != body.Message:
		slog.WarnContext(r.Context(), "request refused; the reply reads it in words", "path", r.URL.Path, "status", status, "error", err)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func writeRequestError(w http.ResponseWriter, r *http.Request, err error) {
	field := "body"
	var param *gen.InvalidParamFormatError
	if errors.As(err, &param) {
		field = param.ParamName
	}
	writeError(w, r, &dataset.FieldError{Field: field, Reason: err.Error()})
}
