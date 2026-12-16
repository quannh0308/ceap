package client

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/quannh0308/ceap/services/internal/platform/client/gen"
)

func TestConnectAsk(t *testing.T) {
	want := gen.ExecutorConfig{Ask: &gen.AskConfig{Channels: map[string]gen.AskChannel{"email": {Enabled: true}}, Approvers: []string{}}}
	api, seen := serveJSON(t, http.StatusOK, want)
	got, err := api.ConnectAsk(context.Background(), "review-request", gen.ExecutorConfigRequest{})
	if err != nil || !got.Ask.Channels["email"].Enabled || seen.Method != http.MethodPut || seen.URL.Path != "/programs/review-request/actions" {
		t.Fatalf("got %+v, err %v, request %s %s", got, err, seen.Method, seen.URL.Path)
	}
	refused, _ := serveJSON(t, http.StatusBadRequest, gen.Error{Code: "unknown_approver"})
	var apiErr *APIError
	if _, err := refused.ConnectAsk(context.Background(), "p", gen.ExecutorConfigRequest{}); !errors.As(err, &apiErr) || apiErr.Body.Code != "unknown_approver" {
		t.Fatalf("err = %v", err)
	}
}

func TestPostResult(t *testing.T) {
	api, seen := serveJSON(t, http.StatusCreated, gen.ResultCaptured{ResultId: "a1", ActionId: "a1"})
	got, err := api.PostResult(context.Background(), gen.ResultSubmission{Token: "t", Kind: gen.Answer})
	if err != nil || got.ActionId != "a1" || seen.URL.Path != "/results" {
		t.Fatalf("got %+v, err %v", got, err)
	}
	answered, _ := serveJSON(t, http.StatusConflict, gen.Error{Code: "already_answered"})
	var apiErr *APIError
	if _, err := answered.PostResult(context.Background(), gen.ResultSubmission{}); !errors.As(err, &apiErr) || apiErr.Body.Code != "already_answered" {
		t.Fatalf("err = %v", err)
	}
}

func TestAskCallsFailWithoutAServer(t *testing.T) {
	api, err := NewAPI(http.DefaultClient, "http://127.0.0.1:1", "t")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := api.ConnectAsk(context.Background(), "p", gen.ExecutorConfigRequest{}); err == nil {
		t.Fatal("connect worked")
	}
	if _, err := api.PostResult(context.Background(), gen.ResultSubmission{}); err == nil {
		t.Fatal("post worked")
	}
}
