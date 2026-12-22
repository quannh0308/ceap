package api

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
)

func TestConvertAskedKeepsEmptyListsWhenARunAsksNothing(t *testing.T) {
	out := gen.FamilyQuestions{Id: "noaa_2023", Roles: []gen.OwnerRole{}, Goals: []string{}, Asked: []gen.AskedQuestion{}, Cannot: []string{}}
	got := convertAsked(out, cube.Questions{Dataset: "noaa_2023", Shape: "measurements"})
	body, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{`"cannot":[]`, `"goals":[]`, `"asked":[]`, `"roles":[]`} {
		if !strings.Contains(string(body), field) {
			t.Fatalf("want %s in %s", field, body)
		}
	}
}
