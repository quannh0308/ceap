package api

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/aws/aws-lambda-go/events"
	"github.com/awslabs/aws-lambda-go-api-proxy/httpadapter"
	"github.com/google/go-cmp/cmp"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/config"
)

const confirmBody = `{"version":2,"entityKey":["stock_code"],"timeColumn":"invoice_date","piiColumns":["customer_id"],"meanings":{"stock_code":"product code"}}`

func retailColumns() []dataset.ColumnProfile {
	low, mean := "12346.0", 15000.5
	return []dataset.ColumnProfile{
		{Name: "stock_code", Type: "string", RowCount: 3000, DistinctCount: 400, TopValues: []dataset.TopValue{{Value: "85123A", Count: 9}}},
		{Name: "invoice_date", Type: "timestamp", RowCount: 3000, DistinctCount: 439},
		{Name: "customer_id", Type: "double", RowCount: 3000, DistinctCount: 341, Min: &low, Max: &low, Mean: &mean,
			TopValues: []dataset.TopValue{{Value: "16254.0", Count: 4}}},
	}
}

func proposedRetail() *dataset.Dataset {
	return &dataset.Dataset{
		ID: "online_retail", Version: 2, Status: dataset.StatusReady, Table: "ceap.ds_online_retail",
		Schema: dataset.Schema{
			Status: dataset.SchemaProposed, Source: dataset.SourceLLM, EntityKey: []string{"stock_code"},
			TimeColumn: "invoice_date", PIIColumns: []string{"customer_id"}, Reasons: []string{"stock_code repeats"},
		},
	}
}

func schemaDeps(d *dataset.Dataset, actor string) Deps {
	return Deps{
		Datasets: &fakeDatasets{latest: d}, Profiles: fakeProfiles{columns: retailColumns()},
		Actor: func(context.Context) string { return actor },
	}
}

func TestPatchDatasetSchemaConfirms(t *testing.T) {
	deps := schemaDeps(proposedRetail(), "user-sub-1")
	code, body := serve(t, deps, http.MethodPatch, "/datasets/online_retail/schema", confirmBody)
	want := map[string]any{
		"status": "CONFIRMED", "source": "llm", "entityKey": []any{"stock_code"}, "timeColumn": "invoice_date",
		"piiColumns": []any{"customer_id"}, "meanings": map[string]any{"stock_code": "product code"},
		"reasons": []any{"stock_code repeats"}, "summary": nil, "suggestedKey": []any{}, "confirmedBy": "user-sub-1",
		"confirmedAt": "2026-12-10T10:00:00Z",
	}
	if code != http.StatusOK {
		t.Fatalf("status = %d, body %v", code, body)
	}
	if diff := cmp.Diff(want, body); diff != "" {
		t.Fatalf("body (-want +got):\n%s", diff)
	}
	if stored := deps.Datasets.(*fakeDatasets).schemas; len(stored) != 1 || stored[0].ConfirmedBy != "user-sub-1" {
		t.Fatalf("stored = %+v", stored)
	}
}

func TestPatchDatasetSchemaErrors(t *testing.T) {
	notReady := proposedRetail()
	notReady.Status = dataset.StatusProfiling
	tests := []struct {
		name   string
		deps   Deps
		body   string
		code   int
		detail map[string]any
	}{
		{"no key", schemaDeps(proposedRetail(), "u"), `{"version":2,"entityKey":[],"timeColumn":"invoice_date","piiColumns":[]}`, 400, map[string]any{"field": "entityKey", "reason": "must name 1 or 2 columns"}},
		{"bad time", schemaDeps(proposedRetail(), "u"), `{"version":2,"entityKey":["stock_code"],"timeColumn":"stock_code","piiColumns":[]}`, 400, map[string]any{"field": "timeColumn", "reason": "must name a timestamp, date or bigint column"}},
		{"bad pii", schemaDeps(proposedRetail(), "u"), `{"version":2,"entityKey":["stock_code"],"timeColumn":"invoice_date","piiColumns":["x"]}`, 400, map[string]any{"field": "piiColumns", "reason": "unknown column x"}},
		{"bad json", schemaDeps(proposedRetail(), "u"), `{`, 400, nil},
		{"missing", schemaDeps(nil, "u"), confirmBody, 404, nil},
		{"old version", schemaDeps(proposedRetail(), "u"), `{"version":1,"entityKey":["stock_code"],"timeColumn":"invoice_date","piiColumns":[]}`, 409, map[string]any{"status": "READY", "version": 2.0}},
		{"not ready", schemaDeps(notReady, "u"), confirmBody, 409, map[string]any{"status": "PROFILING", "version": 2.0}},
		{"no token subject", schemaDeps(proposedRetail(), ""), confirmBody, 401, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, body := serve(t, tt.deps, http.MethodPatch, "/datasets/online_retail/schema", tt.body)
			if code != tt.code {
				t.Fatalf("status = %d, want %d, body %v", code, tt.code, body)
			}
			if tt.detail != nil && !cmp.Equal([]any{tt.detail}, body["details"]) {
				t.Fatalf("details = %v, want %v", body["details"], tt.detail)
			}
		})
	}
}

func TestGetDatasetProfileHidesPIIColumns(t *testing.T) {
	code, body := serve(t, schemaDeps(proposedRetail(), "u"), http.MethodGet, "/datasets/online_retail/profile", "")
	if code != http.StatusOK {
		t.Fatalf("status = %d", code)
	}
	for _, raw := range body["columns"].([]any) {
		c := raw.(map[string]any)
		pii := c["name"] == "customer_id"
		hidden := c["min"] == nil && c["max"] == nil && c["mean"] == nil && c["topValues"] == nil
		if c["masked"] != pii || (pii && !hidden) {
			t.Fatalf("column %v", c)
		}
	}
}

func TestGetDatasetIncludesTheSchemaBlock(t *testing.T) {
	_, body := serve(t, schemaDeps(proposedRetail(), "u"), http.MethodGet, "/datasets/online_retail", "")
	schema := body["schema"].(map[string]any)
	if schema["status"] != "PROPOSED" || schema["source"] != "llm" || schema["confirmedBy"] != nil {
		t.Fatalf("schema = %v", schema)
	}
}

func TestTheTokenSubjectComesFromTheJWTClaims(t *testing.T) {
	deps := schemaDeps(proposedRetail(), "")
	deps.Actor = nil
	adapter := httpadapter.NewV2(newTestHandler(config.Config{Stage: "dev"}, deps))
	event := events.APIGatewayV2HTTPRequest{
		RawPath: "/datasets/online_retail/schema", Body: confirmBody,
		Headers: map[string]string{"content-type": "application/json"},
		RequestContext: events.APIGatewayV2HTTPRequestContext{
			HTTP:       events.APIGatewayV2HTTPRequestContextHTTPDescription{Method: http.MethodPatch, Path: "/datasets/online_retail/schema"},
			Authorizer: &events.APIGatewayV2HTTPRequestContextAuthorizerDescription{JWT: &events.APIGatewayV2HTTPRequestContextAuthorizerJWTDescription{Claims: map[string]string{"sub": "sub-42"}}},
		},
	}
	resp, err := adapter.ProxyWithContext(context.Background(), event)
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(resp.Body), &body); err != nil || body["confirmedBy"] != "sub-42" {
		t.Fatalf("status %d body %s", resp.StatusCode, resp.Body)
	}
	if readTokenSubject(context.Background()) != "" {
		t.Fatal("a plain context has no subject")
	}
}
