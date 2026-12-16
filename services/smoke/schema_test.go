//go:build smoke

package smoke

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/platform/client"
	"github.com/quannh0308/ceap/services/internal/platform/client/gen"
)

const (
	schemaWaitLimit = 3 * time.Minute
	schemaPoll      = 5 * time.Second
)

func waitForSchema(ctx context.Context, t *testing.T, api *client.API, id string) gen.Dataset {
	t.Helper()
	deadline := time.Now().Add(schemaWaitLimit)
	for {
		d, err := api.FetchDataset(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if d.Schema.Status != gen.NONE {
			return d
		}
		if time.Now().After(deadline) {
			t.Fatalf("dataset %s has no schema proposal after %s", id, schemaWaitLimit)
		}
		if err := (wallClock{}).Sleep(ctx, schemaPoll); err != nil {
			t.Fatal(err)
		}
	}
}

func checkRetailProposal(t *testing.T, s gen.Schema) {
	t.Helper()
	if s.Status != gen.PROPOSED || s.Source == nil || *s.Source != "llm" {
		t.Fatalf("schema = %+v, want PROPOSED from llm", s)
	}
	if !slices.Equal(s.EntityKey, []string{"stock_code"}) || s.TimeColumn == nil || *s.TimeColumn != "invoice_date" {
		t.Fatalf("schema = %+v, want key stock_code and time invoice_date", s)
	}
	if !slices.Contains(s.PiiColumns, "customer_id") {
		t.Fatalf("PII columns = %v, want customer_id", s.PiiColumns)
	}
}

func checkMaskedProfile(ctx context.Context, t *testing.T, api *client.API, id string) {
	t.Helper()
	profile, err := api.FetchDatasetProfile(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(profile.Columns, func(c gen.ColumnProfile) bool { return c.Name == "customer_id" })
	if i < 0 {
		t.Fatalf("profile has no customer_id column")
	}
	c := profile.Columns[i]
	if !c.Masked || c.Min != nil || c.Max != nil || c.TopValues != nil {
		t.Fatalf("customer_id profile = %+v, want masked", c)
	}
}

func TestProposeAndConfirmRetailSchema(t *testing.T) {
	ctx := context.Background()
	api := signInAPI(ctx, t)
	id := "smoke_schema_" + time.Now().UTC().Format("200601021504")
	if d := uploadFixture(ctx, t, api, id, retailFixture); d.Status != gen.READY {
		t.Fatalf("dataset = %+v, want READY", d)
	}
	d := waitForSchema(ctx, t, api, id)
	checkRetailProposal(t, d.Schema)
	checkMaskedProfile(ctx, t, api, id)
	confirmed, err := api.ConfirmSchema(ctx, id, gen.SchemaConfirmation{
		Version: d.Version, EntityKey: d.Schema.EntityKey, TimeColumn: *d.Schema.TimeColumn,
		PiiColumns: d.Schema.PiiColumns, Meanings: &d.Schema.Meanings,
	})
	if err != nil {
		t.Fatal(err)
	}
	if confirmed.Status != gen.CONFIRMED || confirmed.ConfirmedBy == nil || confirmed.ConfirmedAt == nil {
		t.Fatalf("confirmed = %+v", confirmed)
	}
}
