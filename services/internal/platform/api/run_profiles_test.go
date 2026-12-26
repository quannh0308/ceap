package api

import (
	"context"
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

func TestARunOfAGroupRecipeOnPeopleProfilesIsRefusedAsTheSaveIs(t *testing.T) {
	g := newRecipeRig()
	subscribers := business.Table{Dataset: "subscribers", Version: 1, Rows: 1000, Key: []string{"subscriber_id"}, Columns: []dataset.ColumnProfile{
		{Name: "subscriber_id", Type: "string", DistinctCount: 1000}, {Name: "churned", Type: "boolean", DistinctCount: 2}, {Name: "tenure_months", Type: "bigint", DistinctCount: 60},
	}}
	f := home.Family{Members: []home.Member{{Table: subscribers}}}
	if !personalProfiles(f)["subscribers"] {
		t.Fatal("the fixture must be a table whose profiles are people's")
	}
	for _, c := range []struct {
		purpose, table string
		refused        bool
	}{{mr.PurposeSegment, "subscribers", true}, {mr.PurposeClassify, "subscribers", false}, {mr.PurposeSegment, "trips", false}} {
		r := mr.Recipe{Schema: mr.Schema, RecipeID: "groups", Family: "telco", Table: c.table, Purpose: c.purpose}
		got := false
		for _, p := range g.s.runProblems(context.Background(), r, f, false) {
			got = got || strings.Contains(p.Reason, "personal store")
		}
		if got != c.refused {
			t.Errorf("%s on %s: refused %v, want %v", c.purpose, c.table, got, c.refused)
		}
	}
}
