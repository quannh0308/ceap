package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/quannh0308/ceap/services/internal/platform/client/gen"
)

func text(v string) *string { return &v }

func proposedDataset() gen.Dataset {
	return gen.Dataset{
		Id: "online_retail", Version: 2, Status: gen.READY,
		Schema: gen.Schema{
			Status: gen.PROPOSED, Source: text("llm"), EntityKey: []string{"stock_code"}, TimeColumn: text("invoice_date"),
			PiiColumns: []string{"customer_id"}, Meanings: map[string]string{"stock_code": "product code", "price": "unit price"},
			Reasons: []string{}, SuggestedKey: []string{},
		},
	}
}

type schemaServer struct {
	dataset gen.Dataset
	patched gen.SchemaConfirmation
	status  int
}

func (s *schemaServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Method == http.MethodGet {
		_ = json.NewEncoder(w).Encode(s.dataset)
		return
	}
	body, _ := io.ReadAll(r.Body)
	_ = json.Unmarshal(body, &s.patched)
	w.WriteHeader(s.status)
	if s.status != http.StatusOK {
		_ = json.NewEncoder(w).Encode(gen.Error{Code: "invalid_request", Message: "timeColumn", Details: []any{}})
		return
	}
	_ = json.NewEncoder(w).Encode(gen.Schema{Status: gen.CONFIRMED, EntityKey: s.patched.EntityKey})
}

func startSchemaServer(t *testing.T, status int) (*API, *schemaServer) {
	t.Helper()
	handler := &schemaServer{dataset: proposedDataset(), status: status}
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	api, err := NewAPI(srv.Client(), srv.URL, "id-token")
	if err != nil {
		t.Fatal(err)
	}
	return api, handler
}

func TestConfirmDatasetAcceptsTheProposal(t *testing.T) {
	api, server := startSchemaServer(t, http.StatusOK)
	prompter := &fakePrompter{lines: []string{"", "", "", "", ""}}
	var out bytes.Buffer
	got, err := ConfirmDataset(context.Background(), api, "online_retail", prompter, &out)
	if err != nil {
		t.Fatal(err)
	}
	want := gen.SchemaConfirmation{
		Version: 2, EntityKey: []string{"stock_code"}, TimeColumn: "invoice_date", PiiColumns: []string{"customer_id"},
		Meanings: &map[string]string{"stock_code": "product code", "price": "unit price"},
	}
	if diff := cmp.Diff(want, server.patched); diff != "" {
		t.Fatalf("patch (-want +got):\n%s", diff)
	}
	labels := []string{"entity key [stock_code]", "time column [invoice_date]", "PII columns [customer_id]", "meaning of price [unit price]", "meaning of stock_code [product code]"}
	if diff := cmp.Diff(labels, prompter.labels); diff != "" || got.Status != gen.CONFIRMED || !strings.Contains(out.String(), `"PROPOSED"`) {
		t.Fatalf("labels (-want +got):\n%s got %+v out %s", diff, got, out.String())
	}
}

func TestConfirmDatasetTakesEdits(t *testing.T) {
	api, server := startSchemaServer(t, http.StatusOK)
	prompter := &fakePrompter{lines: []string{"stock_code, invoice", "-", "customer_id,description", "-", "code of the product"}}
	if _, err := ConfirmDataset(context.Background(), api, "online_retail", prompter, io.Discard); err != nil {
		t.Fatal(err)
	}
	want := gen.SchemaConfirmation{
		Version: 2, EntityKey: []string{"stock_code", "invoice"}, TimeColumn: "", PiiColumns: []string{"customer_id", "description"},
		Meanings: &map[string]string{"stock_code": "code of the product"},
	}
	if diff := cmp.Diff(want, server.patched); diff != "" {
		t.Fatalf("patch (-want +got):\n%s", diff)
	}
}

func TestAskConfirmationDefaultsToTheSuggestedKey(t *testing.T) {
	d := proposedDataset()
	d.Schema.Status, d.Schema.EntityKey, d.Schema.SuggestedKey = gen.NEEDSINPUT, []string{}, []string{"price", "rate"}
	d.Schema.Meanings, d.Schema.TimeColumn = map[string]string{}, nil
	got, err := AskConfirmation(d, &fakePrompter{lines: []string{"", "", ""}})
	if err != nil || !cmp.Equal([]string{"price", "rate"}, got.EntityKey) || got.TimeColumn != "" {
		t.Fatalf("confirmation = %+v, err = %v", got, err)
	}
}

func TestConfirmDatasetErrors(t *testing.T) {
	api, _ := startSchemaServer(t, http.StatusBadRequest)
	_, err := ConfirmDataset(context.Background(), api, "online_retail", &fakePrompter{lines: []string{"", "", "", "", ""}}, io.Discard)
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Status != http.StatusBadRequest {
		t.Fatalf("err = %v", err)
	}
	for lines := range 5 {
		_, err := ConfirmDataset(context.Background(), api, "online_retail", &fakePrompter{lines: make([]string, lines)}, io.Discard)
		if !errors.Is(err, errPrompt) {
			t.Fatalf("with %d lines err = %v", lines, err)
		}
	}
	missing, _ := serveJSON(t, http.StatusNotFound, gen.Error{Code: "not_found", Details: []any{}})
	if _, err := ConfirmDataset(context.Background(), missing, "x", &fakePrompter{}, io.Discard); !errors.As(err, &apiErr) {
		t.Fatalf("err = %v", err)
	}
	if _, err := ConfirmDataset(context.Background(), api, "online_retail", &fakePrompter{}, failingWriter{}); err == nil {
		t.Fatal("want a print error")
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("closed") }
