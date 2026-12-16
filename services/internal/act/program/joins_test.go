package program

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
)

type multiRepo struct {
	fakeRepo
	byID map[string][]dataset.Dataset
	err  error
}

func (m *multiRepo) GetLatestDataset(ctx context.Context, id string) (dataset.Dataset, error) {
	if m.err != nil && id != "online_retail" {
		return dataset.Dataset{}, m.err
	}
	if id == "online_retail" {
		return m.fakeRepo.GetLatestDataset(ctx, id)
	}
	if len(m.byID[id]) == 0 {
		return dataset.Dataset{}, fmt.Errorf("dataset %s: %w", id, dataset.ErrNotFound)
	}
	return m.GetDatasetVersion(ctx, id, len(m.byID[id]))
}

func (m *multiRepo) GetDatasetVersion(ctx context.Context, id string, version int) (dataset.Dataset, error) {
	if id == "online_retail" {
		return m.fakeRepo.GetDatasetVersion(ctx, id, version)
	}
	d := m.byID[id][version-1]
	d.Version = version
	return d, nil
}

func confirmedCustomers() dataset.Dataset {
	return dataset.Dataset{ID: "customers", Status: dataset.StatusReady, Schema: dataset.Schema{Status: dataset.SchemaConfirmed, EntityKey: []string{"customer_id"}}}
}

func joinSpec(joins string) string {
	return strings.Replace(catalogFillYAML, "gaps: gaps.sql\n", "gaps: gaps.sql\njoins:\n"+joins, 1)
}

const joinGapsSQL = "SELECT o.stock_code AS subject, 'description' AS field, FALSE AS discontinued FROM {{dataset}} o JOIN {{dataset:people}} p ON p.customer_id = o.customer_id"

func TestValidateRulesChecksJoins(t *testing.T) {
	tests := []struct {
		name  string
		joins string
		sql   string
		want  []Problem
	}{
		{"valid join", "  people: customers\n", joinGapsSQL, nil},
		{"bad name", "  People: customers\n", strings.ReplaceAll(joinGapsSQL, "people", "People"), []Problem{
			{"joins.People", "the join name must match " + JoinNameRule},
			{"joins.People", "is not read by the gap SQL; use {{dataset:People}} or remove it"},
		}},
		{"bad id", "  people: Customers!\n", joinGapsSQL, []Problem{{"joins.people", "must name a dataset id"}}},
		{"self join", "  people: online_retail\n", joinGapsSQL, []Problem{{"joins.people", "names the program's own dataset; use {{dataset}} instead"}}},
		{"unused join", "  people: customers\n", validGapsSQL, []Problem{{"joins.people", "is not read by the gap SQL; use {{dataset:people}} or remove it"}}},
		{"undeclared join", "  other: customers\n", joinGapsSQL, []Problem{
			{gapsPath, "has the unknown placeholder {{dataset:people}}; use {{dataset}}, {{run_day}} or {{dataset:<join>}} for a name in joins"},
			{"joins.other", "is not read by the gap SQL; use {{dataset:other}} or remove it"},
		}},
		{"too many", "  a: d1\n  b: d2\n  c: d3\n  d: d4\n  e: d5\n", joinGapsSQL, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			b, problems := ParseBundle([]byte(joinSpec(tc.joins)), []byte(tc.sql))
			if len(problems) > 0 {
				t.Fatalf("parse: %v", problems)
			}
			got, _ := ValidateRules(b)
			if tc.name == "too many" {
				if !strings.Contains(fmt.Sprint(got), "may name at most 4 datasets, found 5") {
					t.Fatalf("want an at most 4 problem, got %v", got)
				}
				return
			}
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Fatalf("problems (-want +got):\n%s", diff)
			}
		})
	}
}

func TestCreateProgramChecksJoinedDatasets(t *testing.T) {
	notReady := confirmedCustomers()
	notReady.Status = dataset.StatusIngesting
	unconfirmed := confirmedCustomers()
	unconfirmed.Schema.Status = dataset.SchemaProposed
	tests := []struct {
		name     string
		versions []dataset.Dataset
		want     string
	}{
		{"ready", []dataset.Dataset{confirmedCustomers()}, ""},
		{"older ready version", []dataset.Dataset{confirmedCustomers(), notReady}, ""},
		{"missing", nil, "dataset customers does not exist"},
		{"not ready", []dataset.Dataset{notReady}, "dataset customers has no READY version with a confirmed schema"},
		{"unconfirmed", []dataset.Dataset{unconfirmed}, "dataset customers has no READY version with a confirmed schema"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			repo := &multiRepo{fakeRepo: fakeRepo{versions: []dataset.Dataset{confirmedRetail()}}, byID: map[string][]dataset.Dataset{"customers": tc.versions}}
			ds := DatasetReader{Repo: repo, Profiles: &fakeProfiles{columns: retailColumns()}}
			_, err := submit(&memStore{}, ds, joinSpec("  people: customers\n"), joinGapsSQL)
			if tc.want == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			var pe *ProblemsError
			if !errors.As(err, &pe) {
				t.Fatalf("want problems, got %v", err)
			}
			if diff := cmp.Diff([]Problem{{"joins.people", tc.want}}, pe.Problems); diff != "" {
				t.Fatal(diff)
			}
		})
	}
}

func TestCreateProgramReportsJoinReadErrors(t *testing.T) {
	repo := &multiRepo{fakeRepo: fakeRepo{versions: []dataset.Dataset{confirmedRetail()}}, err: errors.New("boom")}
	ds := DatasetReader{Repo: repo, Profiles: &fakeProfiles{columns: retailColumns()}}
	_, err := submit(&memStore{}, ds, joinSpec("  people: customers\n"), joinGapsSQL)
	if err == nil || !strings.Contains(err.Error(), "check join people") {
		t.Fatalf("got %v", err)
	}
}

func TestReadJoinsReadsTheSpec(t *testing.T) {
	if diff := cmp.Diff(map[string]string{"people": "customers"}, ReadJoins(joinSpec("  people: customers\n"))); diff != "" {
		t.Fatal(diff)
	}
	if ReadJoins(catalogFillYAML) != nil || ReadJoins(": : :") != nil {
		t.Fatal("no joins wanted")
	}
}
