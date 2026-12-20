package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

const (
	guidancePrefix = "GUIDANCE#"
	guidanceSK     = "TEST"
)

// ErrNoGuidance is a start with no guidance plan to start: the family is not trip data, or the zone neighbour table is
// not loaded.
var ErrNoGuidance = errors.New("no guidance plan to start")

// guidanceTest is a started guidance test as it is kept: the plan it was started from and its window.
type guidanceTest struct {
	Plan       cube.Guidance `json:"plan"`
	Start      string        `json:"start"`
	End        string        `json:"end"`
	GoalMetric string        `json:"goalMetric,omitempty"`
	Program    string        `json:"program"`
	Gaps       string        `json:"gaps"`
	DataEnd    string        `json:"dataEnd"`
	Version    int           `json:"version"`
	StartedAt  string        `json:"startedAt"`
	StartedBy  string        `json:"startedBy,omitempty"`
}

// StartGuidance starts the guidance test the family's plan proposes. It refuses a test the power check cannot see,
// and a test whose goal check warns until the owner picks the goal metric. The test reads only rows dated from the
// day after the data ends.
func (s *Server) StartGuidance(ctx context.Context, req gen.StartGuidanceRequestObject) (gen.StartGuidanceResponseObject, error) {
	f, _, err := s.loadFamily(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	if s.deps.Home.Blobs == nil {
		return nil, ErrBriefStoreMissing
	}
	qs, p, reason, err := s.familyAsked(ctx, f)
	if err != nil {
		return nil, err
	}
	if reason != "" || qs.Guidance == nil {
		return nil, &dataset.FieldError{Field: "guidance", Reason: ErrNoGuidance.Error() + ": it needs trip data, its cube and the zone neighbour table"}
	}
	if feed := cube.ReadFeed(f.Table(p.Dataset), p, s.deps.Now()); !feed.Live {
		return nil, &dataset.FieldError{Field: "guidance", Reason: feed.Refusal()}
	}
	metric := ""
	if req.Body != nil && req.Body.GoalMetric != nil {
		metric = *req.Body.GoalMetric
	}
	t, err := newGuidanceTest(*qs.Guidance, p, metric, s.deps.Now(), s.deps.Person(ctx))
	if err != nil {
		return nil, &dataset.FieldError{Field: "guidance", Reason: err.Error()}
	}
	body, err := json.Marshal(t)
	if err != nil {
		return nil, fmt.Errorf("encode the guidance test of %s: %w", f.ID, err)
	}
	if err := s.deps.Home.Blobs.PutBlob(ctx, guidancePrefix+f.ID, guidanceSK, body, s.deps.Now()); err != nil {
		return nil, err
	}
	return gen.StartGuidance202JSONResponse(convertGuidanceTest(t, p.Version)), nil
}

// newGuidanceTest checks a plan before its start and builds the program it publishes through Route.
func newGuidanceTest(g cube.Guidance, p cube.Plan, metric string, now time.Time, who string) (guidanceTest, error) {
	if g.Refused != "" || !g.Power.Passed {
		return guidanceTest{}, errors.New(cmpOr(g.Refused, "the power check did not pass"))
	}
	if g.Conflict != "" && metric == "" {
		return guidanceTest{}, errors.New(g.Conflict)
	}
	var treated, held []string
	for _, pr := range g.Pairs {
		treated, held = append(treated, pr.Treated), append(held, pr.Held)
	}
	b, err := program.GuidanceBundle(program.GuidancePlan{Dataset: p.Dataset, Place: p.Place, Hours: g.Hours, Message: g.Message, Treated: treated, Held: held})
	if err != nil {
		return guidanceTest{}, err
	}
	if problems, _ := program.ValidateRules(b); len(problems) > 0 {
		return guidanceTest{}, fmt.Errorf("the guidance program fails its rules: %s %s", problems[0].Path, problems[0].Message)
	}
	dataEnd := g.DataEnd
	start := nextDay(dataEnd)
	return guidanceTest{Plan: g, Start: start, End: cube.TestEnd(start), GoalMetric: metric, Program: b.SpecYAML, Gaps: b.GapsSQL, DataEnd: dataEnd,
		Version: p.Version, StartedAt: now.UTC().Format(time.RFC3339), StartedBy: who}, nil
}

func nextDay(day string) string {
	t, err := time.Parse(time.DateOnly, day)
	if err != nil {
		return day
	}
	return t.AddDate(0, 0, 1).Format(time.DateOnly)
}

// readGuidanceTest is the family's started test, when there is one.
func (s *Server) readGuidanceTest(ctx context.Context, f home.Family) (*guidanceTest, error) {
	body, ok, err := s.deps.Home.Blobs.GetBlob(ctx, guidancePrefix+f.ID, guidanceSK)
	if err != nil || !ok {
		return nil, err
	}
	var t guidanceTest
	if err := json.Unmarshal(body, &t); err != nil {
		return nil, fmt.Errorf("decode the guidance test of %s: %w", f.ID, err)
	}
	return &t, nil
}

// convertGuidanceTest is a started test with its read. A version no newer than the one it started on holds no row
// inside the window, so the test cannot report.
func convertGuidanceTest(t guidanceTest, latest int) gen.GuidanceTest {
	read := gen.GuidanceRead{Label: "test", Text: cube.NoNewData, PerPair: []float64{}}
	state := "waiting_for_data"
	if latest > t.Version {
		state = "reading"
		read.Text = "A new version arrived; the test reads its rows dated " + t.Start + " to " + t.End + "."
	}
	return gen.GuidanceTest{State: state, Start: t.Start, End: t.End, GoalMetric: optionalText(t.GoalMetric), Program: t.Program, Read: read,
		StartedAt: t.StartedAt, StartedBy: optionalText(t.StartedBy)}
}
