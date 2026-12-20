package api

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/config"
)

func TestAFreeAskTakesAShortFamilyNameOrSaysWhichFamiliesExist(t *testing.T) {
	at := time.Date(2026, 12, 9, 8, 0, 0, 0, time.UTC)
	catalog := &fakeCatalog{datasets: []dataset.Dataset{{ID: "olist_orders_full", UpdatedAt: at}, {ID: "olist_order_items", UpdatedAt: at},
		{ID: "telco_subscribers", UpdatedAt: at}, {ID: "ibm_telco_churn", UpdatedAt: at}}}
	s := NewServer(config.Config{}, Deps{Catalog: catalog, Groups: memGroups{"olist_orders_full": {"olist_order_items"}}})
	for in, want := range map[string]string{"olist": "olist_orders_full", "telco": "telco_subscribers", "olist_order_items": "olist_order_items", "ibm_telco_churn": "ibm_telco_churn"} {
		if got, err := s.askFamilyID(context.Background(), in); err != nil || got != want {
			t.Fatalf("%s: got %q %v, want %q", in, got, err, want)
		}
	}
	_, err := s.askFamilyID(context.Background(), "retail")
	if !errors.Is(err, dataset.ErrNotFound) || !strings.Contains(err.Error(), "ask one of ibm_telco_churn, olist_orders_full, telco_subscribers") {
		t.Fatalf("%v", err)
	}
}
