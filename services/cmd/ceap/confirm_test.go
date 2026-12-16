package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/platform/client"
	"github.com/quannh0308/ceap/services/internal/platform/client/gen"
)

func TestConfirmDatasetPrintsTheConfirmedSchema(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			_ = json.NewEncoder(w).Encode(gen.Dataset{Id: "retail", Version: 1, Schema: gen.Schema{Status: gen.PROPOSED, EntityKey: []string{"code"}}})
			return
		}
		_ = json.NewEncoder(w).Encode(gen.Schema{Status: gen.CONFIRMED, EntityKey: []string{"code"}})
	}))
	defer srv.Close()
	api, err := client.NewAPI(srv.Client(), srv.URL, "token")
	if err != nil {
		t.Fatal(err)
	}
	var out, prompts bytes.Buffer
	p := terminal{in: bufio.NewReader(strings.NewReader("\nday\n\n")), out: &prompts}
	if err := confirmDataset(context.Background(), api, "retail", p, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"CONFIRMED"`) || !strings.Contains(prompts.String(), "entity key [code]") {
		t.Fatalf("out %s prompts %s", out.String(), prompts.String())
	}
	if err := confirmDataset(context.Background(), api, "retail", terminal{in: bufio.NewReader(strings.NewReader("")), out: &prompts}, &out); err != nil {
		t.Fatal(err)
	}
}
