package api

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/quannh0308/ceap/services/internal/api/gen"
	"github.com/quannh0308/ceap/services/internal/dataset"
)

func mapError(err error) (int, gen.Error) {
	body := gen.Error{Message: err.Error(), Details: []any{}}
	var field *dataset.FieldError
	var state *dataset.StatusError
	switch {
	case errors.As(err, &field):
		body.Code, body.Message = "invalid_request", field.Error()
		body.Details = []any{map[string]string{"field": field.Field, "reason": field.Reason}}
		return http.StatusBadRequest, body
	case errors.Is(err, dataset.ErrNoActor):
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
	status, body := mapError(err)
	if status >= http.StatusInternalServerError {
		slog.ErrorContext(r.Context(), "request failed", "path", r.URL.Path, "status", status, "error", err)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func writeRequestError(w http.ResponseWriter, r *http.Request, err error) {
	writeError(w, r, &dataset.FieldError{Field: "body", Reason: err.Error()})
}
