package modelrecipe

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/lambda"
	lambdatypes "github.com/aws/aws-sdk-go-v2/service/lambda/types"
)

type fakePackages struct {
	groups map[string]string
	pkgs   map[string][]Package
	sets   int
	// failVersion is the version whose approval update fails, as when SageMaker throttles every try.
	failVersion int
}

func newFakePackages() *fakePackages {
	return &fakePackages{groups: map[string]string{}, pkgs: map[string][]Package{}}
}

func (f *fakePackages) EnsureGroup(_ context.Context, name, recipeID string) error {
	f.groups[name] = recipeID
	return nil
}

func (f *fakePackages) ListGroups(_ context.Context, prefix string) ([]string, error) {
	var out []string
	for g := range f.groups {
		if strings.HasPrefix(g, prefix) {
			out = append(out, g)
		}
	}
	slices.Sort(out)
	return out, nil
}

func (f *fakePackages) GroupRecipe(_ context.Context, name string) (string, error) {
	return f.groups[name], nil
}

func (f *fakePackages) List(_ context.Context, group string) ([]Package, error) {
	return slices.Clone(f.pkgs[group]), nil
}

func (f *fakePackages) Create(_ context.Context, p PackageSpec) (string, error) {
	if strings.Contains(p.ModelDataURL, "/gone/") {
		return "", fmt.Errorf("%w: %s", ErrArchiveUnreadable, p.ModelDataURL)
	}
	arn := fmt.Sprintf("arn:pkg/%s/%d", p.Group, p.Version)
	f.pkgs[p.Group] = append(f.pkgs[p.Group], Package{Arn: arn, Version: p.Version, Status: p.Status, Description: p.Description, ModelDataURL: p.ModelDataURL})
	return arn, nil
}

func (f *fakePackages) SetApproval(_ context.Context, arn, status, description string) error {
	f.sets++
	if f.failVersion > 0 && strings.HasSuffix(arn, fmt.Sprintf("/%d", f.failVersion)) {
		return fmt.Errorf("ThrottlingException: Rate exceeded")
	}
	for g, ps := range f.pkgs {
		for i := range ps {
			if ps[i].Arn == arn {
				f.pkgs[g][i].Status, f.pkgs[g][i].Description = status, description
				return nil
			}
		}
	}
	return fmt.Errorf("no package %s", arn)
}

func (f *fakePackages) consoleSet(group string, version int, status string) {
	for i := range f.pkgs[group] {
		if f.pkgs[group][i].Version == version {
			f.pkgs[group][i].Status = status
			f.pkgs[group][i].ModifiedAt = time.Date(2026, 12, 24, 9, 30, 0, 0, time.UTC)
		}
	}
}

func (f *fakePackages) status(group string) map[int]string {
	out := map[int]string{}
	for _, p := range f.pkgs[group] {
		out[p.Version] = p.Status
	}
	return out
}

func smModel(v int, passed bool) Model {
	return Model{Version: v, RecipeVersion: 1, Ref: "r", Path: fmt.Sprintf("models/x/%d/", v), Passed: passed,
		Made: Made{Backend: "sagemaker", Learner: "finetune", Artifacts: []string{fmt.Sprintf("s3://b/models/x/%d/model.tar.gz", v)}, ImageDigest: "img@sha256:1", DataVersion: 3}}
}

func registryFixture(t *testing.T, recipeID string) (*Registry, *fakePackages, Recipe) {
	t.Helper()
	s, _, _ := newTestStore()
	ctx := context.Background()
	r := Recipe{Schema: 1, RecipeID: recipeID, Family: "fam-a", Title: "any", Table: "t1"}
	if err := s.PutVersion(ctx, r, Version{Version: 1, MadeBy: "owner", MadeHow: "person"}); err != nil {
		t.Fatal(err)
	}
	glue := Model{Version: 1, RecipeVersion: 1, Ref: "r", Path: "models/x/1/", Passed: true, Made: Made{Backend: "glue"}}
	noArchive := smModel(4, true)
	noArchive.Artifacts = []string{"s3://b/models/x/4/trees.json"}
	all := []Model{glue, smModel(2, true), smModel(3, false), noArchive}
	for i := range all {
		if err := s.PutModel(ctx, recipeID, all[i]); err != nil {
			t.Fatal(err)
		}
	}
	p := newFakePackages()
	return &Registry{Store: s, Packages: p, Stage: "dev", Now: s.Now}, p, r
}

// moveAndSync stores a move and runs the sync, and returns each version's package approval.
func moveAndSync(t *testing.T, g *Registry, p *fakePackages, req MoveRequest) (rep SyncReport, approvals map[int]string) {
	t.Helper()
	ctx := context.Background()
	if _, err := g.Store.Move(ctx, req); err != nil {
		t.Fatal(err)
	}
	var err error
	rep, err = g.Sync(ctx, req.RecipeID)
	if err != nil {
		t.Fatal(err)
	}
	return rep, p.status(PackageGroupName("dev", req.RecipeID))
}

func TestSyncApprovesOnlyTheChampion(t *testing.T) {
	for _, id := range []string{"any-recipe", "renamed-copy-of-it"} {
		g, p, r := registryFixture(t, id)
		rep, got := moveAndSync(t, g, p, MoveRequest{RecipeID: r.RecipeID, Kind: MoveAccept, To: Pointer{1, 1}, By: "owner"})
		if got[2] != PendingApproval || got[3] != Rejected || len(got) != 2 {
			t.Fatalf("%s: statuses %v", id, got)
		}
		if len(rep.Skipped) != 1 || !strings.Contains(rep.Skipped[0], "version 4 records no model archive") {
			t.Fatalf("%s: skipped %v", id, rep.Skipped)
		}
		rep, got = moveAndSync(t, g, p, MoveRequest{RecipeID: r.RecipeID, Kind: MoveAutoPromote, To: Pointer{1, 2}, By: "auto", Reason: "retrained"})
		if got[2] != Approved || got[3] != Rejected || !slices.Equal(rep.Moved, []int{2}) || len(rep.Reverted) != 0 {
			t.Fatalf("%s: after the move %v, report %+v", id, got, rep)
		}
		if _, got = moveAndSync(t, g, p, MoveRequest{RecipeID: r.RecipeID, Kind: MoveRollback, To: Pointer{1, 1}, By: "owner"}); got[2] != PendingApproval {
			t.Fatalf("%s: the old champion is still %s", id, got[2])
		}
	}
}

func TestConsoleChangeIsRevertedAndRecorded(t *testing.T) {
	g, p, r := registryFixture(t, "any-recipe")
	ctx := context.Background()
	if _, err := g.Store.Move(ctx, MoveRequest{RecipeID: r.RecipeID, Kind: MoveAccept, To: Pointer{1, 2}, By: "owner"}); err != nil {
		t.Fatal(err)
	}
	if _, err := g.Sync(ctx, r.RecipeID); err != nil {
		t.Fatal(err)
	}
	group := PackageGroupName("dev", r.RecipeID)
	p.consoleSet(group, 3, Approved)
	reps, err := g.SyncAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(reps) != 1 || !slices.Equal(reps[0].Reverted, []int{3}) {
		t.Fatalf("reports %+v", reps)
	}
	if got := p.status(group); got[3] != Rejected || got[2] != Approved {
		t.Fatalf("statuses %v", got)
	}
	checks, err := g.Store.PageChecks(ctx, r.Family)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(checks, func(c PageCheck) bool { return c.RecipeID == "registry-"+r.RecipeID })
	if i < 0 || len(checks[i].Hits) != 1 || !strings.Contains(checks[i].Hits[0], "set to Approved outside CEAP on 24 Dec 2026 at 09:30 UTC") {
		t.Fatalf("page checks %+v", checks)
	}
	sets := p.sets
	if _, err := g.Sync(ctx, r.RecipeID); err != nil || p.sets != sets {
		t.Fatalf("a clean sync changed packages: %v, %d sets", err, p.sets-sets)
	}
	later := g.Now().Add(8 * 24 * time.Hour)
	g.Now = func() time.Time { return later }
	if _, err := g.Sync(ctx, r.RecipeID); err != nil {
		t.Fatal(err)
	}
	if checks, _ = g.Store.PageChecks(ctx, r.Family); slices.ContainsFunc(checks, func(c PageCheck) bool { return c.RecipeID == "registry-"+r.RecipeID && len(c.Hits) > 0 }) {
		t.Fatal("the revert record outlived a clean week")
	}
}

func TestARevertIsRecordedEvenWhenALaterUpdateFails(t *testing.T) {
	g, p, r := registryFixture(t, "any-recipe")
	ctx := context.Background()
	if _, err := g.Store.Move(ctx, MoveRequest{RecipeID: r.RecipeID, Kind: MoveAccept, To: Pointer{1, 2}, By: "owner"}); err != nil {
		t.Fatal(err)
	}
	if _, err := g.Sync(ctx, r.RecipeID); err != nil {
		t.Fatal(err)
	}
	group := PackageGroupName("dev", r.RecipeID)
	p.consoleSet(group, 2, Rejected)
	p.consoleSet(group, 3, Approved)
	p.failVersion = 3
	if _, err := g.Sync(ctx, r.RecipeID); err == nil {
		t.Fatal("the failed update was not reported")
	}
	checks, _ := g.Store.PageChecks(ctx, r.Family)
	i := slices.IndexFunc(checks, func(c PageCheck) bool { return c.RecipeID == "registry-"+r.RecipeID })
	if i < 0 || len(checks[i].Hits) != 1 || !strings.Contains(checks[i].Hits[0], "version 2 was set to Rejected outside CEAP") {
		t.Fatalf("page checks %+v", checks)
	}
}

func TestAVersionNamesItsPackageOnceItIsMade(t *testing.T) {
	g, p, r := registryFixture(t, "any-recipe")
	ctx := context.Background()
	rep, _ := moveAndSync(t, g, p, MoveRequest{RecipeID: r.RecipeID, Kind: MoveAccept, To: Pointer{1, 2}, By: "owner"})
	if !slices.Equal(rep.Linked, []int{2, 3}) {
		t.Fatalf("linked %v", rep.Linked)
	}
	m, err := g.Store.GetModel(ctx, r.RecipeID, 2)
	if err != nil || m.PackageArn != "arn:pkg/"+PackageGroupName("dev", r.RecipeID)+"/2" || m.Words()["packageArn"] != m.PackageArn {
		t.Fatalf("version 2 names %q (%v)", m.PackageArn, err)
	}
	if again, err := g.Sync(ctx, r.RecipeID); err != nil || len(again.Linked) != 0 {
		t.Fatalf("a second sync linked %v (%v)", again.Linked, err)
	}
	if l := LineageOfVersion(r, m); l.PackageArn != m.PackageArn {
		t.Fatalf("lineage names %q", l.PackageArn)
	}
}

func TestAVersionWhoseArchiveIsGoneIsSkippedAndTheCheckGoesOn(t *testing.T) {
	g, p, r := registryFixture(t, "any-recipe")
	ctx := context.Background()
	gone := smModel(5, true)
	gone.Artifacts = []string{"s3://b/gone/5/model.tar.gz"}
	if err := g.Store.PutModel(ctx, r.RecipeID, gone); err != nil {
		t.Fatal(err)
	}
	rep, got := moveAndSync(t, g, p, MoveRequest{RecipeID: r.RecipeID, Kind: MoveAccept, To: Pointer{1, 2}, By: "owner"})
	if got[2] != Approved || got[3] != Rejected || got[5] != "" {
		t.Fatalf("approvals %v", got)
	}
	if !slices.ContainsFunc(rep.Skipped, func(s string) bool { return strings.Contains(s, "version 5's model archive cannot be read") }) {
		t.Fatalf("skipped %v", rep.Skipped)
	}
}

func TestPackageAdoptedFromElsewhereIsNotADrift(t *testing.T) {
	g, p, r := registryFixture(t, "any-recipe")
	ctx := context.Background()
	group := PackageGroupName("dev", r.RecipeID)
	p.groups[group] = r.RecipeID
	p.pkgs[group] = []Package{{Arn: "arn:x", Version: 2, Status: PendingApproval, Description: "made by a job"}}
	rep, err := g.Sync(ctx, r.RecipeID)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Reverted) != 0 || !slices.Equal(rep.Moved, []int{2}) || !strings.HasPrefix(p.pkgs[group][0].Description, approvalMark) {
		t.Fatalf("report %+v, package %+v", rep, p.pkgs[group][0])
	}
}

func TestPackageGroupNameFitsAndStaysApart(t *testing.T) {
	a := "a" + strings.Repeat("x", 78) + "1"
	b := "a" + strings.Repeat("x", 78) + "2"
	na, nb := PackageGroupName("prod", a), PackageGroupName("prod", b)
	if len(na) > maxGroupName || na == nb || !strings.HasPrefix(na, "ceap-prod-a") {
		t.Fatalf("%q %q", na, nb)
	}
	if PackageGroupName("dev", "short-one") != "ceap-dev-short-one" {
		t.Fatal(PackageGroupName("dev", "short-one"))
	}
}

type fakeInvoker struct{ in []*lambda.InvokeInput }

func (f *fakeInvoker) Invoke(_ context.Context, in *lambda.InvokeInput, _ ...func(*lambda.Options)) (*lambda.InvokeOutput, error) {
	f.in = append(f.in, in)
	return &lambda.InvokeOutput{}, nil
}

func TestSyncAfterMoveAsksWithoutWaiting(t *testing.T) {
	inv := &fakeInvoker{}
	s, _, _ := newTestStore()
	seed(t, s, Recipe{Schema: 1, RecipeID: "any-recipe", Family: "f"}, 1, 1)
	s.PostMoveHooks = []PostMoveHook{SyncAfterMove(inv, "ceap-dev-registry-sync"), SyncAfterMove(inv, "")}
	rec, err := s.Move(context.Background(), MoveRequest{RecipeID: "any-recipe", Kind: MoveAccept, To: Pointer{1, 1}, By: "owner"})
	if err != nil {
		t.Fatal(err)
	}
	if len(inv.in) != 1 || inv.in[0].InvocationType != lambdatypes.InvocationTypeEvent {
		t.Fatalf("invocations %+v", inv.in)
	}
	var got SyncRequest
	if err := json.Unmarshal(inv.in[0].Payload, &got); err != nil || got.RecipeID != "any-recipe" || got.Move != rec.SK {
		t.Fatalf("payload %s", inv.in[0].Payload)
	}
}

func TestLineageReadsBothWays(t *testing.T) {
	s, _, _ := newTestStore()
	ctx := context.Background()
	r := Recipe{RecipeID: "any-recipe", Table: "t1"}
	m := smModel(2, true)
	m.SnapshotID, m.CodeVersion = "snap-9", "abc123"
	for range 2 {
		if err := s.RecordLineage(ctx, r, m); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.RecordLineage(ctx, r, Model{Version: 5, Ref: "r"}); err != nil {
		t.Fatal(err)
	}
	got, err := s.LineageOf(ctx, "t1", 3)
	if err != nil || len(got) != 1 || got[0].RecipeID != "any-recipe" || got[0].ModelVersion != 2 {
		t.Fatalf("data version 3 lists %+v (%v)", got, err)
	}
	back := LineageOfVersion(r, m)
	if back.DataVersion != "3" || back.SnapshotID != "snap-9" || back.CodeVersion != "abc123" || back.JobArn != NotRecorded || back.Table != "t1" {
		t.Fatalf("version 2 reads %+v", back)
	}
}

func TestARetrainOnTheSameDataVersionAddsItsOwnLineageRow(t *testing.T) {
	s, _, _ := newTestStore()
	ctx := context.Background()
	r := Recipe{RecipeID: "any-recipe", Table: "t1"}
	for _, v := range []int{2, 3} {
		if err := s.RecordLineage(ctx, r, smModel(v, true)); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.LineageOf(ctx, "t1", 3)
	if err != nil || len(got) != 2 || got[0].ModelVersion+got[1].ModelVersion != 5 {
		t.Fatalf("two versions on data version 3 give two rows, got %+v (%v)", got, err)
	}
}
