package client

import (
	"context"
	"errors"
	"fmt"

	"github.com/quannh0308/ceap/services/internal/platform/client/gen"
)

func (a *API) CreateProgram(ctx context.Context, specYAML, gapsSQL string) (out gen.ProgramCreated, created bool, err error) {
	resp, err := a.client.PostProgramsWithResponse(ctx, gen.ProgramSubmission{SpecYaml: specYAML, GapsSql: gapsSQL})
	if err != nil {
		return gen.ProgramCreated{}, false, fmt.Errorf("create program: %w", err)
	}
	switch {
	case resp.JSON201 != nil:
		return *resp.JSON201, true, nil
	case resp.JSON200 != nil:
		return *resp.JSON200, false, nil
	}
	failure := pickError(resp.StatusCode(), resp.JSON400, resp.JSON409, resp.JSON413, resp.JSON502)
	return gen.ProgramCreated{}, false, fmt.Errorf("create program: %w", failure)
}

func (a *API) FetchProgram(ctx context.Context, id string, version *int) (gen.ProgramVersion, error) {
	resp, err := a.client.GetProgramWithResponse(ctx, id, &gen.GetProgramParams{Version: version})
	if err != nil {
		return gen.ProgramVersion{}, fmt.Errorf("fetch program %s: %w", id, err)
	}
	if resp.JSON200 == nil {
		return gen.ProgramVersion{}, fmt.Errorf("fetch program %s: %w", id, pickError(resp.StatusCode(), resp.JSON400, resp.JSON404))
	}
	return *resp.JSON200, nil
}

func (a *API) DraftProgram(ctx context.Context, req gen.ProgramDraftRequest) (gen.ProgramDraft, error) {
	resp, err := a.client.PostProgramDraftWithResponse(ctx, req)
	if err != nil {
		return gen.ProgramDraft{}, fmt.Errorf("draft program: %w", err)
	}
	if resp.JSON200 == nil {
		failure := pickError(resp.StatusCode(), resp.JSON400, resp.JSON404, resp.JSON409, resp.JSON502, resp.JSON503)
		return gen.ProgramDraft{}, fmt.Errorf("draft program: %w", failure)
	}
	return *resp.JSON200, nil
}

func ReadProblems(err error) []gen.ProgramIssue {
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Body == nil || apiErr.Body.Code != "invalid_program" {
		return nil
	}
	var out []gen.ProgramIssue
	for _, d := range apiErr.Body.Details {
		m, ok := d.(map[string]any)
		if !ok {
			continue
		}
		path, _ := m["path"].(string)
		message, _ := m["message"].(string)
		out = append(out, gen.ProgramIssue{Path: path, Message: message})
	}
	return out
}
