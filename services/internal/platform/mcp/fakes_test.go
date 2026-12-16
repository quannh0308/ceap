package mcp

import (
	"context"
	"errors"
	"fmt"

	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

type fakeHandler struct {
	gen.StrictServerInterface
	dataset gen.Dataset
	run     gen.Run
	action  gen.ActionDetail
	calls   []string
}

func (f *fakeHandler) GetDataset(_ context.Context, req gen.GetDatasetRequestObject) (gen.GetDatasetResponseObject, error) {
	f.calls = append(f.calls, "GetDataset")
	if req.Id == "boom" {
		return nil, errors.New("boom")
	}
	return gen.GetDataset200JSONResponse(f.dataset), nil
}

func (f *fakeHandler) GetRun(_ context.Context, _ gen.GetRunRequestObject) (gen.GetRunResponseObject, error) {
	f.calls = append(f.calls, "GetRun")
	return gen.GetRun200JSONResponse(f.run), nil
}

func (f *fakeHandler) PostProgramDraft(_ context.Context, _ gen.PostProgramDraftRequestObject) (gen.PostProgramDraftResponseObject, error) {
	f.calls = append(f.calls, "PostProgramDraft")
	return gen.PostProgramDraft200JSONResponse{}, nil
}

func (f *fakeHandler) PostProgramPreview(_ context.Context, req gen.PostProgramPreviewRequestObject) (gen.PostProgramPreviewResponseObject, error) {
	f.calls = append(f.calls, "PostProgramPreview")
	return gen.PostProgramPreview202JSONResponse{RunId: "run-" + req.Id, Status: "running"}, nil
}

func (f *fakeHandler) GetRunAction(_ context.Context, req gen.GetRunActionRequestObject) (gen.GetRunActionResponseObject, error) {
	f.calls = append(f.calls, "GetRunAction")
	if f.action.ActionId != req.ActionId {
		return nil, fmt.Errorf("no action %s: %w", req.ActionId, store.ErrActionNotFound)
	}
	return gen.GetRunAction200JSONResponse(f.action), nil
}

func (f *fakeHandler) GetProgramReadout(_ context.Context, _ gen.GetProgramReadoutRequestObject) (gen.GetProgramReadoutResponseObject, error) {
	f.calls = append(f.calls, "GetProgramReadout")
	return gen.GetProgramReadout503JSONResponse{Body: gen.Error{Code: "readout_running", Message: "retry"}, Headers: gen.GetProgramReadout503ResponseHeaders{RetryAfter: 5}}, nil
}

func (f *fakeHandler) ListApps(context.Context, gen.ListAppsRequestObject) (gen.ListAppsResponseObject, error) {
	f.calls = append(f.calls, "ListApps")
	return gen.ListApps200JSONResponse{Items: []gen.AppSummary{}}, nil
}

func (f *fakeHandler) GetApp(_ context.Context, req gen.GetAppRequestObject) (gen.GetAppResponseObject, error) {
	f.calls = append(f.calls, "GetApp")
	return gen.GetApp200JSONResponse{Id: req.Id}, nil
}
