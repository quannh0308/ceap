package api

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
)

type fakeHomeReads struct {
	gen.StrictServerInterface
	refused map[string]bool
}

func (f fakeHomeReads) refuse(id string) error {
	if f.refused[id] {
		return errors.New("refused")
	}
	return nil
}

func (f fakeHomeReads) GetPipeline(_ context.Context, r gen.GetPipelineRequestObject) (gen.GetPipelineResponseObject, error) {
	return gen.GetPipeline200JSONResponse{Id: r.Id}, f.refuse(r.Id)
}

func (f fakeHomeReads) GetDataset(_ context.Context, r gen.GetDatasetRequestObject) (gen.GetDatasetResponseObject, error) {
	if err := f.refuse(r.Id); err != nil {
		return nil, err
	}
	previous := int64(10)
	failing := map[string]int64{"a": 40, "b": 12}[r.Id]
	return gen.GetDataset200JSONResponse{Id: r.Id, Findings: &[]gen.Finding{{Failing: failing, Previous: &previous}}}, nil
}

func (f fakeHomeReads) GetDatasetInsights(_ context.Context, r gen.GetDatasetInsightsRequestObject) (gen.GetDatasetInsightsResponseObject, error) {
	if err := f.refuse(r.Id); err != nil {
		return nil, err
	}
	return gen.GetDatasetInsights200JSONResponse{Id: r.Id}, nil
}

func (f fakeHomeReads) ListDataNeeds(_ context.Context, r gen.ListDataNeedsRequestObject) (gen.ListDataNeedsResponseObject, error) {
	if err := f.refuse(r.Id); err != nil {
		return nil, err
	}
	return gen.ListDataNeeds200JSONResponse{Id: r.Id}, nil
}

func (f fakeHomeReads) ListDataProposals(_ context.Context, r gen.ListDataProposalsRequestObject) (gen.ListDataProposalsResponseObject, error) {
	return gen.ListDataProposals200JSONResponse{Id: r.Id}, f.refuse(r.Id)
}

func TestHomeReadsKeepsOnlyThePartsTheGuardLets(t *testing.T) {
	s := &Server{reads: fakeHomeReads{refused: map[string]bool{"secret": true}}}
	ids := &[]string{"a", "secret", "a", "b"}
	resp, err := s.GetHomeReads(context.Background(), gen.GetHomeReadsRequestObject{Params: gen.GetHomeReadsParams{Pipelines: ids, Insights: ids, Needs: ids, Proposals: ids}})
	if err != nil {
		t.Fatal(err)
	}
	out := gen.HomeReads(resp.(gen.GetHomeReads200JSONResponse))
	if len(out.Insights) != 1 || out.Insights[0].Id != "a" || len(out.Steady) != 1 || out.Steady[0] != "b" {
		t.Errorf("insights %+v steady %v: want a's insights, since its finding grew 4 times, and b steady", out.Insights, out.Steady)
	}
	for part, n := range map[string]int{"pipelines": len(out.Pipelines), "needs": len(out.Needs), "proposals": len(out.Proposals)} {
		if n != 2 {
			t.Errorf("%s: %d parts, want a and b only", part, n)
		}
	}
	for _, p := range out.Pipelines {
		if p.Id == "secret" {
			t.Error("a refused pipeline was returned")
		}
	}
}

func TestHomeReadsRefusesALongList(t *testing.T) {
	ids := make([]string, maxHomeReads+1)
	for i := range ids {
		ids[i] = "d" + strings.Repeat("x", i%5)
	}
	_, err := (&Server{reads: fakeHomeReads{}}).GetHomeReads(context.Background(), gen.GetHomeReadsRequestObject{Params: gen.GetHomeReadsParams{Needs: &ids}})
	if err == nil || !strings.Contains(err.Error(), "80") {
		t.Fatalf("err = %v, want the 80-id limit", err)
	}
}
