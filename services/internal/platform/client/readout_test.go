package client

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/quannh0308/ceap/services/internal/platform/client/gen"
)

func TestFetchReadout(t *testing.T) {
	api, seen := serveJSON(t, http.StatusOK, gen.Readout{ProgramId: "review-request", Status: "ok"})
	got, body, err := api.FetchReadout(context.Background(), "review-request", gen.GetProgramReadoutParams{})
	if err != nil || got.Status != "ok" || len(body) == 0 || seen.URL.Path != "/programs/review-request/readout" {
		t.Fatalf("got %+v, err %v, path %s", got, err, seen.URL.Path)
	}
	pending, _ := serveJSON(t, http.StatusServiceUnavailable, gen.Error{Code: "readout_pending"})
	if _, _, err := pending.FetchReadout(context.Background(), "review-request", gen.GetProgramReadoutParams{}); !errors.Is(err, ErrUnexpectedStatus) {
		t.Fatalf("err = %v", err)
	}
}
