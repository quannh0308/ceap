package pipeline

import (
	"strings"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/understand/cube"
	"github.com/quannh0308/ceap/services/internal/understand/findings"
)

func foundFixture() *Understanding {
	now := time.Date(2026, 12, 19, 13, 0, 0, 0, time.UTC)
	passed := &findings.Judge{Name: "ari", Value: 0.9, Bar: 0.8, Passed: true}
	return &Understanding{Family: sixFamilies()[0].family, Hidden: map[string]bool{}, Now: now,
		Plan: &cube.Plan{Dataset: "nyc_yellow", Version: 2, Place: "pu_location_id", Shape: cube.ShapeTrip},
		Sources: []cube.Enriched{
			{Source: cube.Source{ID: "taxi_zones", Title: "NYC zones", License: "public domain", Join: map[string]string{"place": "location_id"}}, Status: cube.EnrichLoaded},
			{Source: cube.Source{ID: "weather", Title: "Central Park weather", License: "public domain", Join: map[string]string{"time": "date"}}, Status: cube.EnrichLoaded},
		},
		Findings: &findings.Findings{Runs: []findings.Run{
			{Finder: findings.Forecast, State: "succeeded", At: "2026-12-18T22:20:00Z", Judge: &findings.Judge{Passed: false}},
			{Finder: findings.Segments, State: "succeeded", At: "2026-12-18T22:20:00Z", Judge: passed, RunID: "jr_1"},
			{Finder: findings.Changes, State: "skipped", Skip: "No change finder: under 13 months of data."},
		}}}
}

func TestThePictureGainsTheModelsLaneBetweenReadAndPredict(t *testing.T) {
	pic := DrawUnderstanding(foundFixture(), "A joined dataset")
	var names []string
	for _, l := range pic.Lanes {
		names = append(names, l.Name)
	}
	if strings.Join(names, "|") != strings.Join([]string{LaneData, LaneRead, LaneFound, LanePredict, LaneProposes}, "|") {
		t.Fatalf("lanes %v", names)
	}
	found := lanesByName(pic)[LaneFound].Cards
	if len(found) != 3 || found[0].Title != "Forecast" || !found[0].Dashed || found[0].Line != "Did not pass its check; not shown" {
		t.Fatalf("forecast %+v", found)
	}
	if found[1].Title != "Groups" || found[1].Dashed || found[1].Link != "models/segments" || found[1].Run.Last != "2026-12-18T22:20:00Z" {
		t.Errorf("groups %+v", found[1])
	}
	if !found[2].Dashed || found[2].Line != "No change finder: under 13 months of data." {
		t.Errorf("changes %+v", found[2])
	}
	checkRunWords(t, pic)
}

func TestOutsideDataSitsWithYourDataAndJoinsByALabelledLineIntoNoStep(t *testing.T) {
	pic := DrawUnderstanding(foundFixture(), "A joined dataset")
	data := lanesByName(pic)[LaneData]
	if !data.Unordered {
		t.Error("the data lane holds outside data, so it is a set")
	}
	labels := map[string]string{}
	for _, a := range pic.Arrows {
		if strings.HasPrefix(a.From, "s:") {
			if !strings.HasPrefix(a.To, "t:") {
				t.Errorf("an outside card points into a step: %+v", a)
			}
			labels[a.From] = a.Label
		}
	}
	if labels["s:taxi_zones"] != "joins on pickup zone" || labels["s:weather"] != "joins on day" {
		t.Fatalf("join labels %v", labels)
	}
}

func TestBeforeAnyFinderRanTheLaneIsOneCardThatSaysWhen(t *testing.T) {
	u := foundFixture()
	u.Findings = nil
	found := lanesByName(DrawUnderstanding(u, "x"))[LaneFound].Cards
	if len(found) != 1 || !found[0].Dashed || found[0].Run == nil || !found[0].Run.Auto {
		t.Fatalf("%+v", found)
	}
}

func TestAFailedRunReadsInPlainWordsNotItsRawError(t *testing.T) {
	u := foundFixture()
	u.Findings.Runs[0] = findings.Run{Finder: findings.Forecast, State: findings.StateFailed, At: "2026-12-20T22:02:39Z",
		Skip: "An error occurred while calling o477.create. A table with an identical name already exists in the namespace."}
	c := lanesByName(DrawUnderstanding(u, "x"))[LaneFound].Cards[0]
	if !c.Dashed || strings.Contains(c.Line, "o477") || !strings.HasPrefix(c.Line, "Last run stopped on an error") || len(c.Line) > MaxLine {
		t.Fatalf("%+v", c)
	}
}
