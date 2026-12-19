package built

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/models/pipeline"
	"github.com/quannh0308/ceap/services/internal/understand/writeup"
)

func telcoBuilt(at time.Time) writeup.Built {
	return writeup.Built{ReadAt: at,
		Items: []writeup.BuiltItem{{Purpose: "your subscribers, as loaded", Store: StoreTables, Bytes: 13_000_000, Engineer: "ds_telco_subscribers"}},
		Counts: []writeup.Count{
			{Kind: CountTables, Words: "tables in S3 Tables", N: 18},
			{Kind: CountFinders, Words: "model finders", N: 3},
			{Kind: CountKnowledge, Words: "knowledge entries", N: 54},
			{Kind: CountAnswers, Words: "answers you asked for", N: 4, History: true},
		}}
}

func TestSentenceReadsAsTheTelcoMockAndSaysWhenTheSizeIsOld(t *testing.T) {
	at := time.Date(2026, 12, 19, 21, 0, 0, 0, time.UTC)
	b := telcoBuilt(at)
	if got := Sentence(b, at.Add(time.Hour)); got != "Built 18 tables in S3 Tables (13 MB), 3 model finders and 54 knowledge entries." {
		t.Errorf("sentence %q", got)
	}
	if got := Sentence(b, at.Add(49*time.Hour)); !strings.Contains(got, "(13 MB, size from 19 Dec)") {
		t.Errorf("old sentence %q", got)
	}
}

func TestSentenceUsesTheSingularAndLeavesOutWhatIsNone(t *testing.T) {
	b := writeup.Built{ReadAt: time.Now(), Counts: []writeup.Count{
		{Kind: CountTables, Words: "tables in S3 Tables", N: 1}, {Kind: CountFinders, Words: "model finders", N: 1},
		{Kind: CountModels, Words: "fraud model", N: 1}, {Kind: CountKnowledge, Words: "knowledge entries", N: 1},
	}}
	if got := Sentence(b, time.Now()); got != "Built 1 table in S3 Tables (0 KB), 1 model finder, 1 fraud model and 1 knowledge entry." {
		t.Errorf("sentence %q", got)
	}
	none := writeup.Built{ReadAt: time.Now(), Counts: []writeup.Count{{Kind: CountFinders, Words: "model finders"}}}
	if got := Sentence(none, time.Now()); got != "Built 0 tables in S3 Tables (0 KB)." {
		t.Errorf("empty sentence %q", got)
	}
}

func TestFoldKeepsHistoryApartAndEngineerNamesForTheEngineer(t *testing.T) {
	b := telcoBuilt(time.Now())
	b.Items[0].Retained = 2_500_000_000
	owner := Fold(b, false)
	want := []string{"your subscribers, as loaded 13 MB", "plus about 2.50 GB of retained snapshots until they expire (rough)",
		"In CEAP's state table (DynamoDB): keeps 4 answers you asked for (history)."}
	if !slices.Equal(owner, want) {
		t.Errorf("owner fold %q", owner)
	}
	if eng := Fold(b, true); !strings.HasSuffix(eng[0], ", ds_telco_subscribers") {
		t.Errorf("engineer fold %q", eng)
	}
	b.Counts = append(b.Counts, writeup.Count{Kind: CountChecks, Words: "checks", N: 28}, writeup.Count{Kind: CountPrograms, Words: "programs"})
	if got := Fold(b, false)[2]; got != "In CEAP's state table (DynamoDB): 28 checks; and keeps 4 answers you asked for (history)." {
		t.Errorf("state line %q", got)
	}
}

func TestSizes(t *testing.T) {
	cases := map[int64][2]string{
		37_610_000_000: {"37.6 GB", "37.61 GB"},
		194_220_797:    {"194 MB", "0.19 GB"},
		7_925:          {"8 KB", "8 KB"},
		3_000_000:      {"3 MB", "3 MB"},
	}
	for n, want := range cases {
		if TotalSize(n) != want[0] || FoldSize(n) != want[1] {
			t.Errorf("%d: %s, %s", n, TotalSize(n), FoldSize(n))
		}
	}
}

func TestFlowResourcesNameEachAWSResourceOnce(t *testing.T) {
	flows := pipeline.Flows{Live: []pipeline.Flow{{Title: "Understand with models",
		Steps: []pipeline.FlowStep{
			{Name: "Cube", Engineer: &pipeline.StepEngineer{Service: "glue", Resource: "ceap-dev-cube"}},
			{Name: "Analyst", Engineer: &pipeline.StepEngineer{Service: "stepfunctions", Resource: "ceap-dev-understand-with-models"}},
			{Name: "Refresh", Engineer: &pipeline.StepEngineer{Service: "stepfunctions", Resource: "ceap-dev-understand-with-models"}},
			{Name: "Owner view"},
		},
		Triggers: []pipeline.Trigger{{Words: "Every day 04:00 UTC", Resource: "ceap-dev-catch-up-daily"}, {Words: "After each new version"}},
	}}}
	got := FlowResources(flows)
	if len(got) != 3 || got[0].Store != "Glue" || got[1].Store != "Step Functions" || got[2].Engineer != "ceap-dev-catch-up-daily" || got[2].Store != "EventBridge" {
		t.Errorf("resources %+v", got)
	}
}
