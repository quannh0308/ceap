package cube

import (
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/prove/readout"
)

func TestAZoneReadsByNameAndBoroughAndKeepsItsIDOutOfTheLabel(t *testing.T) {
	names := readZoneRows([]readout.Row{{"186.0", "Penn Station/Madison Sq West", "Manhattan"}, {"1", "Newark Airport", "EWR"}, {"264", "NV", "Unknown"}, {"9", "", "Queens"}})
	want := PlaceNames{"186": "Penn Station/Madison Sq West (Manhattan)", "1": "Newark Airport (EWR)", "264": "NV"}
	got := names.Labels()
	if len(got) != len(want) {
		t.Fatalf("labels %v", got)
	}
	for id, label := range want {
		if got[id] != label || strings.Contains(got[id], id) {
			t.Errorf("zone %s reads %q, want %q", id, got[id], label)
		}
	}
}
