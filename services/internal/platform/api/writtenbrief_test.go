package api

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
)

type fakeBriefs struct{ found bool }

func (f fakeBriefs) ReadWrittenBrief(_ context.Context, family string) (gen.WrittenBrief, bool, error) {
	return gen.WrittenBrief{Id: family, State: "2.3f9a1c07", Learnt: []gen.BriefItem{}, Suggests: []gen.BriefSuggestion{}}, f.found, nil
}

type fakeDomains struct{ got []string }

func (f *fakeDomains) SetDomain(_ context.Context, family, domain, person string) (time.Time, error) {
	f.got = []string{family, domain, person}
	return time.Date(2026, 12, 19, 21, 0, 0, 0, time.UTC), nil
}

type countWriter struct{ n *int }

func (w countWriter) Write(context.Context, string) error { *w.n++; return nil }

func TestTheBriefRoutesAnswer501UntilTheirLanesAreWired(t *testing.T) {
	h := newHomeFixture()
	if code, got := serve(t, h.deps, http.MethodGet, "/families/shop_orders/written-brief", ""); code != http.StatusNotImplemented || got["code"] != "not_implemented" {
		t.Fatalf("brief %d %v", code, got)
	}
	if code, _ := serve(t, h.deps, http.MethodPut, "/families/shop_orders/domain", `{"domain":"online_shop"}`); code != http.StatusNotImplemented {
		t.Fatalf("domain %d", code)
	}
}

func TestTheBriefRoutesCallTheLaneInterfaces(t *testing.T) {
	h := newHomeFixture()
	h.deps.Person = func(context.Context) string { return "owner" }
	d := &fakeDomains{}
	h.deps.Writeup = WriteupDeps{Briefs: fakeBriefs{}, Domains: d}
	if code, _ := serve(t, h.deps, http.MethodGet, "/families/shop_orders/written-brief", ""); code != http.StatusNotFound {
		t.Fatalf("no brief yet: %d", code)
	}
	h.deps.Writeup.Briefs = fakeBriefs{found: true}
	if code, got := serve(t, h.deps, http.MethodGet, "/families/shop_orders/written-brief", ""); code != http.StatusOK || got["state"] != "2.3f9a1c07" {
		t.Fatalf("brief %d %v", code, got)
	}
	code, got := serve(t, h.deps, http.MethodPut, "/families/shop_orders/domain", `{"domain":"online_shop"}`)
	if code != http.StatusOK || got["setAt"] != "2026-12-19T21:00:00Z" || len(d.got) != 3 || d.got[1] != "online_shop" || d.got[2] != "owner" {
		t.Fatalf("domain %d %v %v", code, got, d.got)
	}
	if code, _ := serve(t, h.deps, http.MethodPut, "/families/shop_orders/domain", `{"domain":"Not A Domain"}`); code != http.StatusBadRequest {
		t.Fatalf("bad domain %d", code)
	}
}

func TestTheComposerRunsOnlyWithTheSwitchOn(t *testing.T) {
	n := 0
	s := &Server{deps: Deps{Writeup: WriteupDeps{Built: countWriter{&n}, Runs: countWriter{&n}}}}
	if err := s.writeSnapshots(context.Background(), "nyc_yellow"); err != nil || n != 2 {
		t.Fatalf("snapshots %d %v", n, err)
	}
	c := &fakeComposer{}
	s.deps.Writeup.Composer = c
	_ = s.composeBrief(context.Background(), "nyc_yellow")
	s.deps.Writeup.Compose = true
	_ = s.composeBrief(context.Background(), "nyc_yellow")
	if c.n != 1 {
		t.Fatalf("composed %d times, want once with the switch on", c.n)
	}
}

type fakeComposer struct{ n int }

func (c *fakeComposer) Compose(context.Context, string) error { c.n++; return nil }

func TestTheSweepStopsWritingSnapshotsNearItsDeadline(t *testing.T) {
	n := 0
	s := &Server{deps: Deps{Writeup: WriteupDeps{Built: countWriter{&n}}}}
	ctx, cancel := context.WithTimeout(context.Background(), snapshotMargin/2)
	defer cancel()
	s.writeSnapshotsUntilDeadline(ctx, []string{"nyc_yellow", "card_history"})
	if n != 0 {
		t.Fatalf("wrote %d snapshots inside the margin", n)
	}
	s.writeSnapshotsUntilDeadline(context.Background(), []string{"nyc_yellow", "card_history"})
	if n != 2 {
		t.Fatalf("wrote %d snapshots with no deadline", n)
	}
}

type briefsOf map[string]gen.WrittenBrief

func (b briefsOf) ReadWrittenBrief(_ context.Context, family string) (gen.WrittenBrief, bool, error) {
	w, ok := b[family]
	return w, ok, nil
}

func TestTheSweepWritesTheBriefOfAFamilyThatHasNoneOrAnOldOne(t *testing.T) {
	c := &fakeComposer{}
	s := &Server{deps: Deps{Writeup: WriteupDeps{Compose: true, Composer: c,
		Briefs: briefsOf{"nyc_yellow": {}, "card_history": {Stale: true}}}}}
	s.writeSnapshotsUntilDeadline(context.Background(), []string{"nyc_yellow", "card_history", "olist_orders_full"})
	if c.n != 2 {
		t.Fatalf("composed %d briefs, want the old one and the missing one", c.n)
	}
}
