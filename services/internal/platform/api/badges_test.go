package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
)

type fakeBadgeReads struct {
	fakeHomeReads
	open map[string]int
}

func (f fakeBadgeReads) ListDataProposals(_ context.Context, r gen.ListDataProposalsRequestObject) (gen.ListDataProposalsResponseObject, error) {
	out := gen.ListDataProposals200JSONResponse{Id: r.Id, Proposals: []gen.GoalProposal{{State: "accepted"}}}
	for range f.open[r.Id] {
		out.Proposals = append(out.Proposals, gen.GoalProposal{State: "open"})
	}
	return out, f.refuse(r.Id)
}

func TestBadgesCountEqualsTheSumOfThePerFamilyReads(t *testing.T) {
	f := fakeBadgeReads{fakeHomeReads: fakeHomeReads{refused: map[string]bool{"secret": true}}, open: map[string]int{"a": 2, "b": 0, "c": 5, "secret": 9}}
	s := &Server{reads: f}
	ids := []string{"a", "b", "c", "secret"}
	want := 0
	for _, id := range ids {
		resp, err := f.ListDataProposals(context.Background(), gen.ListDataProposalsRequestObject{Id: id})
		if err != nil {
			continue
		}
		for _, p := range resp.(gen.ListDataProposals200JSONResponse).Proposals {
			if p.State == "open" {
				want++
			}
		}
	}
	if got := s.countOpenProposalsOf(context.Background(), ids); got != want || got != 7 {
		t.Errorf("badge %d, per-family sum %d, want 7 and no count from a family the guard refuses", got, want)
	}
}

func TestGlobalPageTimingTakesOnlyAGlobalRoute(t *testing.T) {
	for page, ok := range map[string]bool{"models": true, "home": true, "data/olist": false, "products": false} {
		if isGlobalPage(page) != ok {
			t.Errorf("%s: %v", page, !ok)
		}
	}
}

func TestOnlyAWriteThatCanChangeACountEndsTheSideMenuCopy(t *testing.T) {
	spec, err := os.ReadFile("../../../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	server, err := os.ReadFile("gen/server.gen.go")
	if err != nil {
		t.Fatal(err)
	}
	for op := range keepsBadges {
		if !strings.Contains(string(spec), "operationId: "+op+"\n") {
			t.Errorf("keepsBadges names %q, which is no operation of the API", op)
		}
		named := strings.ToUpper(op[:1]) + op[1:]
		if !strings.Contains(string(server), `middleware(handler, "`+named+`")`) {
			t.Errorf("the handler middleware names %q as %q no more", op, named)
		}
	}
	for _, c := range []struct {
		op   string
		ends bool
	}{{"PostPageTiming", false}, {"AskCeap", false}, {"DecideDataProposal", true}} {
		blobs := &memBlobs{items: map[string][]byte{}}
		s := &Server{deps: Deps{Home: HomeDeps{Blobs: blobs}, Now: time.Now}}
		h := s.markWrites(func(context.Context, http.ResponseWriter, *http.Request, any) (any, error) { return nil, nil }, c.op)
		if _, err := h(context.Background(), nil, httptest.NewRequest(http.MethodPost, "/x", http.NoBody), nil); err != nil {
			t.Fatal(err)
		}
		if _, ok, _ := blobs.GetBlob(context.Background(), badgesEpoch, badgesSK); ok != c.ends {
			t.Errorf("%s ends the side menu copy: %v, want %v", c.op, ok, c.ends)
		}
	}
	for _, op := range []string{"decideDataProposal", "decideProposal", "acceptRecipe", "rollbackModel", "postDatasets", "setFamilyPacks"} {
		if keepsBadges[op] {
			t.Errorf("%s can change a count the side menu shows, so it must end the stored copy", op)
		}
	}
}
