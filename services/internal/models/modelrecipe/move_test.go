package modelrecipe

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"pgregory.net/rapid"

	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/recipetest"
)

func newTestStore() (*Store, *recipetest.DB, *recipetest.S3) {
	db, objects := recipetest.NewDB(), &recipetest.S3{}
	s := NewStore(db, objects, "state", "artifacts")
	clock := time.Date(2026, 12, 22, 3, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	s.Now = func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		clock = clock.Add(time.Second)
		return clock
	}
	return s, db, objects
}

func seed(t interface{ Fatal(...any) }, s *Store, r Recipe, versions, models int) {
	ctx := context.Background()
	for v := 1; v <= versions; v++ {
		if err := s.PutVersion(ctx, r, Version{Version: v, MadeBy: "owner", MadeHow: "person"}); err != nil {
			t.Fatal(err)
		}
	}
	for m := 1; m <= models; m++ {
		if err := s.PutModel(ctx, r.RecipeID, Model{Version: m, RecipeVersion: 1, Ref: r.RecipeID, Path: fmt.Sprintf("models/%s/%d/", r.RecipeID, m), Passed: true}); err != nil {
			t.Fatal(err)
		}
	}
}

func readCopy(db *recipetest.DB, ref string) string {
	it := db.Items["MODEL#"+ref+"|CHAMPION"]
	if it == nil {
		return "none"
	}
	return recipetest.Str(it["version"])
}

func TestStoredVersionsAndModelsNeverChange(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		s, _, _ := newTestStore()
		ctx := context.Background()
		r := Recipe{Schema: 1, RecipeID: "prop-recipe", Family: "f", Title: "first"}
		n := rapid.IntRange(1, 5).Draw(rt, "n")
		seed(rt, s, r, n, n)
		for range rapid.IntRange(1, 10).Draw(rt, "writes") {
			rewrite(ctx, rt, s, r, rapid.IntRange(1, n).Draw(rt, "v"), rapid.String().Draw(rt, "title"))
		}
	})
}

func rewrite(ctx context.Context, rt *rapid.T, s *Store, r Recipe, v int, title string) {
	changed := r
	changed.Title = title
	if err := s.PutVersion(ctx, changed, Version{Version: v, MadeBy: "x"}); !errors.Is(err, ErrExists) {
		rt.Fatalf("second put of version %d: %v", v, err)
	}
	if err := s.PutModel(ctx, r.RecipeID, Model{Version: v, Path: "other"}); !errors.Is(err, ErrExists) {
		rt.Fatalf("second put of model %d: %v", v, err)
	}
	got, err := s.GetVersion(ctx, r.RecipeID, v)
	if err != nil {
		rt.Fatal(err)
	}
	if back, _ := got.Recipe(); back.Title != "first" {
		rt.Fatalf("version %d changed to %q", v, back.Title)
	}
	if m, _ := s.GetModel(ctx, r.RecipeID, v); m.Path != fmt.Sprintf("models/%s/%d/", r.RecipeID, v) {
		rt.Fatalf("model %d changed to %s", v, m.Path)
	}
}

func TestEveryMoveHasABackupAMoveItemAndOneWriter(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		s, db, objects := newTestStore()
		ctx := context.Background()
		r := Recipe{Schema: 1, RecipeID: "prop-moves", Family: "f"}
		seed(rt, s, r, 3, 6)
		if _, err := s.Move(ctx, MoveRequest{RecipeID: r.RecipeID, Kind: MoveAccept, To: Pointer{1, 1}, By: "owner"}); err != nil {
			rt.Fatal(err)
		}
		moves := 1
		for range rapid.IntRange(1, 12).Draw(rt, "moves") {
			if randomMove(ctx, rt, s, db, objects, r.RecipeID) {
				moves++
			}
		}
		recs, err := s.Moves(ctx, r.RecipeID, 0)
		if err != nil || len(recs) != moves {
			rt.Fatalf("%d MOVE items for %d moves: %v", len(recs), moves, err)
		}
	})
}

func randomMove(ctx context.Context, rt *rapid.T, s *Store, db *recipetest.DB, objects *recipetest.S3, recipeID string) bool {
	kind := rapid.SampledFrom(MoveKinds).Draw(rt, "kind")
	to := Pointer{rapid.IntRange(1, 3).Draw(rt, "rv"), rapid.IntRange(0, 6).Draw(rt, "mv")}
	rec, err := s.Move(ctx, MoveRequest{RecipeID: recipeID, Kind: kind, To: to, By: "rule", Reason: "test"})
	if errors.Is(err, ErrBadMove) {
		return false
	}
	if err != nil {
		rt.Fatal(err)
	}
	if _, ok := objects.Objects[rec.BackupKey]; !ok || rec.From == nil {
		rt.Fatalf("move %+v has no backup", rec)
	}
	live, _ := s.GetLive(ctx, recipeID)
	want := "none"
	if live.Champion.Version > 0 {
		want = fmt.Sprint(live.Champion.Version)
	}
	if got := readCopy(db, recipeID); got != want {
		rt.Fatalf("after %s the champion copy is %s, live is %s", kind, got, want)
	}
	return true
}

func TestAnAutoPromotionRollsBackToTheModelItReplaced(t *testing.T) {
	s, db, objects := newTestStore()
	ctx := context.Background()
	r := Recipe{Schema: 1, RecipeID: "auto-back", Family: "f"}
	seed(t, s, r, 1, 2)
	if _, err := s.Move(ctx, MoveRequest{RecipeID: r.RecipeID, Kind: MoveAccept, To: Pointer{1, 1}, By: "owner"}); err != nil {
		t.Fatal(err)
	}
	rec, err := s.Move(ctx, MoveRequest{RecipeID: r.RecipeID, Kind: MoveAutoPromote, To: Pointer{1, 2}, By: "auto-promotion", Reason: "retrained"})
	if err != nil || rec.From.ModelVersion != 1 {
		t.Fatalf("%+v %v", rec, err)
	}
	var b backup
	if err := json.Unmarshal([]byte(objects.Objects[rec.BackupKey]), &b); err != nil || b.Live.Champion.Version != 1 {
		t.Fatalf("backup %+v %v", b, err)
	}
	if _, err := s.Move(ctx, MoveRequest{RecipeID: r.RecipeID, Kind: MoveRollback, To: *rec.From, By: "owner"}); err != nil {
		t.Fatal(err)
	}
	if live, _ := s.GetLive(ctx, r.RecipeID); live.Champion.Version != 1 || readCopy(db, r.RecipeID) != "1" {
		t.Fatalf("live %+v copy %s", live, readCopy(db, r.RecipeID))
	}
	if _, err := s.Move(ctx, MoveRequest{RecipeID: r.RecipeID, Kind: MoveRetire, To: Pointer{1, 0}, By: "owner"}); err != nil {
		t.Fatal(err)
	}
	if readCopy(db, r.RecipeID) != "none" {
		t.Fatal("a retire left the champion copy")
	}
	if _, err := s.Move(ctx, MoveRequest{RecipeID: r.RecipeID, Kind: MoveRollback, To: Pointer{1, 1}, By: "owner", Reason: "undo the retire"}); err != nil {
		t.Fatal(err)
	}
	if live, _ := s.GetLive(ctx, r.RecipeID); live.Champion.Version != 1 || readCopy(db, r.RecipeID) != "1" {
		t.Fatalf("the rollback of a retire: live %+v copy %s", live, readCopy(db, r.RecipeID))
	}
}

func TestOnlyOneOfTwoMovesFromTheSamePointerWins(t *testing.T) {
	s, _, _ := newTestStore()
	ctx := context.Background()
	r := Recipe{Schema: 1, RecipeID: "race", Family: "f"}
	seed(t, s, r, 1, 3)
	if _, err := s.Move(ctx, MoveRequest{RecipeID: r.RecipeID, Kind: MoveAccept, To: Pointer{1, 1}, By: "owner"}); err != nil {
		t.Fatal(err)
	}
	old, _ := s.GetLive(ctx, r.RecipeID)
	next, err := s.planMove(ctx, MoveRequest{RecipeID: r.RecipeID, Kind: MoveAutoPromote, To: Pointer{1, 2}, By: "a"}, old, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.swapLive(ctx, r.RecipeID, next, old, true); err != nil {
		t.Fatal(err)
	}
	if err := s.swapLive(ctx, r.RecipeID, next, old, true); !errors.Is(err, ErrMoved) {
		t.Fatalf("a stale move won: %v", err)
	}
}

func TestBadMovesAreRefused(t *testing.T) {
	s, _, _ := newTestStore()
	ctx := context.Background()
	r := Recipe{Schema: 1, RecipeID: "bad-moves", Family: "f"}
	seed(t, s, r, 2, 2)
	for _, req := range []MoveRequest{
		{RecipeID: r.RecipeID, Kind: "jump", To: Pointer{1, 1}, By: "x"},
		{RecipeID: r.RecipeID, Kind: MoveAutoPromote, To: Pointer{1, 1}, By: "x"},
		{RecipeID: r.RecipeID, Kind: MoveAccept, To: Pointer{9, 0}, By: "x"},
		{RecipeID: r.RecipeID, Kind: MoveAccept, To: Pointer{1, 9}, By: "x"},
		{RecipeID: r.RecipeID, Kind: MoveAccept, To: Pointer{1, 1}},
	} {
		if _, err := s.Move(ctx, req); !errors.Is(err, ErrBadMove) {
			t.Errorf("%+v: %v", req, err)
		}
	}
	if _, err := s.Move(ctx, MoveRequest{RecipeID: r.RecipeID, Kind: MoveAccept, To: Pointer{2, 1}, By: "x"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Move(ctx, MoveRequest{RecipeID: r.RecipeID, Kind: MoveAutoPromote, To: Pointer{2, 2}, By: "x"}); !errors.Is(err, ErrBadMove) {
		t.Fatalf("a model of another version was auto-promoted: %v", err)
	}
	if _, err := s.Move(ctx, MoveRequest{RecipeID: r.RecipeID, Kind: MoveRollback, To: Pointer{2, 1}, By: "x"}); !errors.Is(err, ErrBadMove) {
		t.Fatalf("a rollback to the same pointer passed: %v", err)
	}
}

func TestRemedyModes(t *testing.T) {
	s, _, _ := newTestStore()
	ctx := context.Background()
	r := Recipe{Schema: 1, RecipeID: "remedy", Family: "fam"}
	seed(t, s, r, 1, 1)
	if _, err := s.Move(ctx, MoveRequest{RecipeID: r.RecipeID, Kind: MoveAccept, To: Pointer{1, 1}, By: "owner"}); err != nil {
		t.Fatal(err)
	}
	if res, err := s.ApplyRemedy(ctx, r, RemedyOff, "ladder", "worse"); err != nil || res.Version != 0 {
		t.Fatalf("off: %+v %v", res, err)
	}
	res, err := s.ApplyRemedy(ctx, r, RemedyPropose, "ladder", "worse")
	if live, _ := s.GetLive(ctx, r.RecipeID); err != nil || res.Version != 2 || res.Move != nil || live.RecipeVersion != 1 {
		t.Fatalf("propose: %+v %v live %d", res, err, live.RecipeVersion)
	}
	res, err = s.ApplyRemedy(ctx, r, RemedyAuto, "ladder", "worse")
	if live, _ := s.GetLive(ctx, r.RecipeID); err != nil || res.Version != 3 || res.Move == nil || live.RecipeVersion != 3 {
		t.Fatalf("auto: %+v %v live %d", res, err, live.RecipeVersion)
	}
	list, err := s.List(ctx, "fam")
	if err != nil || len(list) != 1 || list[0].RecipeID != "remedy" {
		t.Fatalf("list %+v %v", list, err)
	}
	vs, err := s.Versions(ctx, r.RecipeID)
	if err != nil || len(vs) != 3 {
		t.Fatalf("versions %d %v", len(vs), err)
	}
}

func TestPairsAndBlocksAreStoredOnce(t *testing.T) {
	s, _, _ := newTestStore()
	ctx := context.Background()
	pairs := []Pair{{Treated: "161", Held: "237"}}
	if err := s.PutPairs(ctx, "nyc", 1, pairs); err != nil {
		t.Fatal(err)
	}
	if err := s.PutPairs(ctx, "nyc", 1, nil); !errors.Is(err, ErrExists) {
		t.Fatalf("pairs changed: %v", err)
	}
	got, err := s.GetPairs(ctx, "nyc", 1)
	if err != nil || len(got) != 1 || got[0].Held != "237" {
		t.Fatalf("%+v %v", got, err)
	}
	if err := s.PutBlock(ctx, "nyc", BlockVersion{Block: BlockSelect, Version: 1, Body: "{}", Contract: "select/1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetPairs(ctx, "nyc", 2); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing pairs: %v", err)
	}
}

type deleteDenied struct{ *recipetest.DB }

func (deleteDenied) DeleteItem(context.Context, *dynamodb.DeleteItemInput, ...func(*dynamodb.Options)) (*dynamodb.DeleteItemOutput, error) {
	return nil, errors.New("AccessDeniedException: not authorized to perform: dynamodb:DeleteItem")
}

func TestAMoveWhoseReadCopyFailsStillRunsItsHooksAndSaysItIsLive(t *testing.T) {
	s, db, objects := newTestStore()
	ctx := context.Background()
	seed(t, s, Recipe{Schema: 1, RecipeID: "any-recipe", Family: "f"}, 1, 1)
	if _, err := s.Move(ctx, MoveRequest{RecipeID: "any-recipe", Kind: MoveAccept, To: Pointer{1, 1}, By: "owner"}); err != nil {
		t.Fatal(err)
	}
	denied := NewStore(deleteDenied{db}, objects, "state", "artifacts")
	denied.Now = s.Now
	var hooked []string
	denied.PostMoveHooks = []PostMoveHook{func(_ context.Context, id string, rec MoveRecord) error {
		hooked = append(hooked, id+"@"+rec.SK)
		return nil
	}}
	rec, err := denied.Move(ctx, MoveRequest{RecipeID: "any-recipe", Kind: MoveRetire, To: Pointer{1, 0}, By: "owner"})
	if !errors.Is(err, ErrFollowUp) || !strings.Contains(err.Error(), "dynamodb:DeleteItem") {
		t.Fatalf("want the follow-up error with its cause, got %v", err)
	}
	if rec.SK == "" || len(hooked) != 1 || hooked[0] != "any-recipe@"+rec.SK {
		t.Fatalf("the hooks must run for the stored move: rec %+v hooked %v", rec, hooked)
	}
	live, err := s.GetLive(ctx, "any-recipe")
	if err != nil || live.Champion.Version != 0 {
		t.Fatalf("LIVE %+v %v", live, err)
	}
}
