package api

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/quannh0308/ceap/services/internal/api/gen"
	"github.com/quannh0308/ceap/services/internal/config"
	"github.com/quannh0308/ceap/services/internal/store"
)

func TestGetRunActionReportsAMissingAction(t *testing.T) {
	s := NewServer(config.Config{Stage: "dev"}, Deps{})
	_, err := s.GetRunAction(context.Background(), gen.GetRunActionRequestObject{RunId: "r1", ActionId: "a1"})
	if !errors.Is(err, store.ErrActionNotFound) {
		t.Fatalf("error = %v", err)
	}
	status, body := MapError(err)
	if status != http.StatusNotFound || body.Code != "action_not_found" {
		t.Fatalf("got %d %s", status, body.Code)
	}
}
