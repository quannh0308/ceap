package api

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/understand/timeline"
)

func understoodRig(at time.Time) recipeRig {
	g := newRecipeRig()
	deps := g.s.deps
	deps.Timeline = &fakeTimeline{marks: []timeline.Mark{{Step: timeline.StepBrief, UnderstoodAt: at}}}
	g.s = NewServer(config.Config{}, deps)
	return g
}

func filedVersions(t *testing.T, g recipeRig, ids []string) {
	t.Helper()
	ctx := context.Background()
	for _, id := range ids {
		v, err := g.store.GetVersion(ctx, id, 1)
		if err != nil || v.MadeHow != mr.MadeHowFiler || v.MadeBy != mr.MadeByCEAP {
			t.Fatalf("%s: %+v %v", id, v, err)
		}
		if n, _ := g.store.NextVersion(ctx, id); n != 2 {
			t.Fatalf("%s has a second version", id)
		}
		if _, err := g.store.GetLive(ctx, id); !errors.Is(err, mr.ErrNotFound) {
			t.Fatalf("%s is live: %v", id, err)
		}
	}
}

func TestTheFilerProposesRecipesForAnUnderstoodFamilyAndNothingGoesLive(t *testing.T) {
	g := understoodRig(fixedNow.Add(-time.Hour))
	d, _ := g.s.recipes()
	got := g.s.fileFamily(context.Background(), d, "shop_orders", fixedNow)
	if got.State != FiledProposed || len(got.Filed) == 0 {
		t.Fatalf("%+v", got)
	}
	filedVersions(t, g, got.Filed)
	if len(g.flows.started) != 0 {
		t.Fatalf("the filer started runs: %v", g.flows.started)
	}
	out, err := g.s.ListRecipes(context.Background(), gen.ListRecipesRequestObject{Id: "shop_orders"})
	list, ok := out.(gen.ListRecipes200JSONResponse)
	if err != nil || !ok || len(list.Recipes) != len(got.Filed) {
		t.Fatalf("%+v %v", out, err)
	}
	for _, r := range list.Recipes {
		if r.Proposed == nil || !*r.Proposed || r.ProposedWhy == nil || !strings.Contains(*r.ProposedWhy, "until you approve it") {
			t.Fatalf("%s is not shown as proposed: %+v", r.RecipeId, r)
		}
	}
}

func TestTheFilerFilesOnceAndLeavesAFamilyWithRecipesAlone(t *testing.T) {
	g := understoodRig(fixedNow.Add(-time.Hour))
	ctx := context.Background()
	d, _ := g.s.recipes()
	first := g.s.fileFamily(ctx, d, "shop_orders", fixedNow)
	again := g.s.fileFamily(ctx, d, "shop_orders", fixedNow.Add(time.Hour))
	if first.State != FiledProposed || again.State != FiledHas || len(again.Filed) != 0 {
		t.Fatalf("%+v then %+v", first, again)
	}
	filedVersions(t, g, first.Filed)

	person := newRecipeRig()
	person.create(t)
	deps := person.s.deps
	deps.Timeline = &fakeTimeline{marks: []timeline.Mark{{Step: timeline.StepBrief, UnderstoodAt: fixedNow.Add(-time.Hour)}}}
	person.s = NewServer(config.Config{}, deps)
	pd, _ := person.s.recipes()
	if got := person.s.fileFamily(ctx, pd, "shop_orders", fixedNow); got.State != FiledHas {
		t.Fatalf("a family with a person's recipe was filed: %+v", got)
	}
	if rows, _ := person.store.List(ctx, "shop_orders"); len(rows) != 1 {
		t.Fatalf("rows %v", rows)
	}
}

func TestOverlappingFilerRunsFileOneFamilyOnce(t *testing.T) {
	g := understoodRig(fixedNow.Add(-time.Hour))
	ctx := context.Background()
	d, _ := g.s.recipes()
	held, err := g.store.ClaimFiling(ctx, "shop_orders", "filer-other", "x", fixedNow, filerLease)
	if err != nil || !held {
		t.Fatal(held, err)
	}
	if got := g.s.fileFamily(ctx, d, "shop_orders", fixedNow.Add(time.Minute)); got.State != FiledHeld {
		t.Fatalf("a held family was filed: %+v", got)
	}
	if rows, _ := g.store.List(ctx, "shop_orders"); len(rows) != 0 {
		t.Fatalf("rows %v", rows)
	}
	late := g.s.fileFamily(ctx, d, "shop_orders", fixedNow.Add(filerLease+time.Minute))
	if late.State != FiledProposed {
		t.Fatalf("an expired claim kept the family: %+v", late)
	}
}

func TestTwoFilerRunsAtOnceFileOneFamilyOnce(t *testing.T) {
	ctx := context.Background()
	both := understoodRig(fixedNow.Add(-time.Hour))
	bd, _ := both.s.recipes()
	var wg sync.WaitGroup
	results := make([]FamilyFiling, 2)
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i] = both.s.fileFamily(ctx, bd, "shop_orders", fixedNow)
		}(i)
	}
	wg.Wait()
	filed := 0
	for _, r := range results {
		if r.State == FiledProposed {
			filed++
		}
	}
	if filed != 1 {
		t.Fatalf("two runs at once filed %d times: %+v", filed, results)
	}
	filedVersions(t, both, results[0].Filed)
	filedVersions(t, both, results[1].Filed)
}

func TestTheFilerWaitsForUnderstandingAndTheQualityCheckReportsAFamilyLeftWithout(t *testing.T) {
	ctx := context.Background()
	g := newRecipeRig()
	d, _ := g.s.recipes()
	if got := g.s.fileFamily(ctx, d, "shop_orders", fixedNow); got.State != FiledNotYet {
		t.Fatalf("%+v", got)
	}
	late := understoodRig(fixedNow.Add(-3 * time.Hour))
	f, _, err := late.s.loadFamily(ctx, "shop_orders")
	if err != nil {
		t.Fatal(err)
	}
	issues := late.s.unfiledIssues(ctx, f)
	if len(issues) != 1 || issues[0].FixBy != "ceap" || !strings.Contains(issues[0].Label, "proposed no recipe") || !strings.Contains(issues[0].Label, "has not run") {
		t.Fatalf("%+v", issues)
	}
	ld, _ := late.s.recipes()
	late.s.fileFamily(ctx, ld, "shop_orders", fixedNow)
	if issues := late.s.unfiledIssues(ctx, f); len(issues) != 0 {
		t.Fatalf("a filed family is still reported: %+v", issues)
	}
	early := understoodRig(fixedNow.Add(-time.Hour))
	if issues := early.s.unfiledIssues(ctx, f); len(issues) != 0 {
		t.Fatalf("reported inside the filer's window: %+v", issues)
	}
}

func TestFinderRecipesTakeTheirUnitFromTheReadingNotTheName(t *testing.T) {
	trip := mr.FinderRecipe("any_table", "forecast", mr.FinderUnit(true))
	plain := mr.FinderRecipe("nyc_yellow", "anomalies", mr.FinderUnit(false))
	if trip.Unit.Kind != mr.UnitZoneHour || trip.Arms.Kind != mr.ArmsPairs || plain.Unit.Kind != mr.UnitDataset || plain.Purpose != mr.PurposeAnomaly {
		t.Fatalf("%+v %+v", trip.Unit, plain.Unit)
	}
}

func TestAGroupFinderGroupsAnEntityOfItsOwnTableAndATripForecastCountsRides(t *testing.T) {
	g := newRecipeRig()
	f, _, err := g.s.loadFamily(context.Background(), "shop_orders")
	if err != nil {
		t.Fatal(err)
	}
	u := entityUnit(f, "shop_orders")
	columns := factsOf(f).Columns["shop_orders"]
	if u.Kind == mr.UnitDataset || len(u.Key) == 0 || !slices.Contains(columns, u.Key[0]) {
		t.Fatalf("unit %+v, columns %v", u, columns)
	}
	if got := entityUnit(f, "no_such_table"); got.Kind != mr.UnitDataset {
		t.Fatalf("%+v", got)
	}
	r := withTripMeasures(mr.FinderRecipe("trips", "forecast", mr.FinderUnit(true)))
	target, err := mr.Settings[mr.TargetSettings](r.Block(mr.BlockTarget))
	if err != nil || !slices.Equal(target.Measures, []string{"rides"}) {
		t.Fatalf("%+v %v", target, err)
	}
}

func TestAFinderThatOnlyFindsOnZoneHoursIsApprovedWithNoPairStep(t *testing.T) {
	g := newRecipeRig()
	ctx := context.Background()
	r := mr.FinderRecipe("trips", "anomalies", mr.FinderUnit(true))
	if err := g.store.PutVersion(ctx, r, mr.Version{Version: 1, MadeBy: mr.MadeByCEAP, MadeHow: mr.MadeHowFiler}); err != nil {
		t.Fatal(err)
	}
	pairs := &failingPairs{}
	g.s.deps.Recipes.Pairs = pairs
	v1 := 1
	if _, err := g.s.AcceptRecipe(ctx, gen.AcceptRecipeRequestObject{Id: "trips", Rid: r.RecipeID, Body: &gen.RecipeAccept{RecipeVersion: &v1}}); err != nil || pairs.calls != 0 {
		t.Fatalf("calls %d %v", pairs.calls, err)
	}
	if live, err := g.store.GetLive(ctx, r.RecipeID); err != nil || live.RecipeVersion != 1 {
		t.Fatalf("%+v %v", live, err)
	}
}

func TestTheFilerDoesNotProposeAZoneHourPickThatAcceptWouldRefuse(t *testing.T) {
	g := newRecipeRig()
	ctx := context.Background()
	f, _, err := g.s.loadFamily(ctx, "shop_orders")
	if err != nil {
		t.Fatal(err)
	}
	pick := mr.FinderRecipe("shop_orders", "segments", mr.FinderUnit(true))
	why, err := g.s.acceptRefusal(ctx, f, pick)
	if err != nil || !strings.Contains(why, "no guidance window") {
		t.Fatalf("%q %v", why, err)
	}
	if why, err := g.s.acceptRefusal(ctx, f, mr.FinderRecipe("shop_orders", "anomalies", mr.FinderUnit(true))); why != "" || err != nil {
		t.Fatalf("a finder that only finds was refused: %q %v", why, err)
	}
}
