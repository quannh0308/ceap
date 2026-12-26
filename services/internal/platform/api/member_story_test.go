package api

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

func readingsTable(id string, stations, rows int64, from, to string) business.Table {
	return business.Table{Dataset: id, Version: 1, Rows: rows, Key: []string{"date"}, Columns: []dataset.ColumnProfile{
		{Name: "id", Type: "string", DistinctCount: stations, TopValues: []dataset.TopValue{{Value: "USW00094728", Count: rows}}},
		{Name: "date", Type: "bigint", DistinctCount: 57000, Min: &from, Max: &to},
		{Name: "element", Type: "string", DistinctCount: 59},
		{Name: "data_value", Type: "bigint", DistinctCount: 2000},
	}}
}

func paymentsTable(id string, rows int64) business.Table {
	from, to := "1993-01-01", "1998-12-31"
	return business.Table{Dataset: id, Version: 2, Rows: rows, Time: "date", Columns: []dataset.ColumnProfile{
		{Name: id + "_id", Type: "bigint", DistinctCount: rows}, {Name: "account_id", Type: "bigint", DistinctCount: 4500},
		{Name: "date", Type: "date", DistinctCount: 2000, Min: &from, Max: &to},
		{Name: "amount", Type: "double", DistinctCount: rows / 2},
	}}
}

func putCube(t *testing.T, b *memBlobs, id string, version int, status string) {
	t.Helper()
	body, _ := json.Marshal(cube.State{Status: status, Version: version, At: "2026-12-25T13:00:50Z"})
	b.items[fmt.Sprintf("%s%s/VERSION#%06d", cube.StatePrefix, id, version)] = body
}

// Tuned on the NOAA family: its story reads the one station with the longest history, so the year table of every
// station keeps its own story. Proven on a loans table beside its account's transactions, which no test tuned.
func TestEveryMemberWithItsOwnBuiltCubeButTheStoryMemberTellsItsOwnStory(t *testing.T) {
	for _, c := range []struct {
		name      string
		lead, own business.Table
		other     business.Table
	}{
		{"weather", readingsTable("central_park", 1, 466034, "18690101", "20261211"), readingsTable("year_2023", 44415, 38294489, "20230101", "20231231"),
			business.Table{Dataset: "stations", Version: 1, Rows: 120000, Columns: []dataset.ColumnProfile{{Name: "id", Type: "string", DistinctCount: 120000}}}},
		{"bank", paymentsTable("trans", 1056320), paymentsTable("loan", 682), paymentsTable("order", 6471)},
	} {
		t.Run(c.name, func(t *testing.T) {
			blobs := &memBlobs{items: map[string][]byte{}}
			f := home.Family{ID: c.lead.Dataset, Members: []home.Member{{Table: c.own},
				{Table: c.lead}, {Table: c.other}}}
			s := NewServer(config.Config{Stage: "dev"}, Deps{Home: HomeDeps{Blobs: blobs}})
			lead, ok, _ := s.storyMember(context.Background(), f)
			if !ok || lead.Dataset != c.lead.Dataset {
				t.Fatalf("story member %+v", lead)
			}
			putCube(t, blobs, c.lead.Dataset, c.lead.Version, cube.StatusBuilt)
			putCube(t, blobs, c.own.Dataset, c.own.Version, cube.StatusBuilt)
			putCube(t, blobs, c.other.Dataset, c.other.Version, cube.StatusSkipped)
			got := s.ownStories(context.Background(), f)
			if len(got) != 1 || got[0].plan.Dataset != c.own.Dataset || got[0].plan.Version != c.own.Version {
				t.Fatalf("own stories %+v", got)
			}
		})
	}
}
