package recipelists

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/recipetest"
)

func TestListsArePutReadAndListedNewestFirst(t *testing.T) {
	ctx := context.Background()
	s := New(recipetest.NewDB(), "state")
	for _, day := range []string{"2026-12-20", "2026-12-21"} {
		if err := s.Put(ctx, List{RecipeID: "busy", ListDate: day, RunID: "r-" + day, Treated: 10, Holdout: 10, WrittenAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	l, err := s.Get(ctx, "busy", "2026-12-20", "r-2026-12-20")
	if err != nil || l.Treated != 10 {
		t.Fatalf("%+v %v", l, err)
	}
	l.Sent = 8
	if err := s.Put(ctx, l); err != nil {
		t.Fatal(err)
	}
	all, err := s.Lists(ctx, "busy")
	if err != nil || len(all) != 2 || all[0].ListDate != "2026-12-21" || all[1].Sent != 8 {
		t.Fatalf("%+v %v", all, err)
	}
	if _, err := s.Get(ctx, "busy", "2026-01-01", "x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing list: %v", err)
	}
}

func TestTheLakeCountsWinOnceTheListsJobWroteThemAndTheMeasureKeepsThem(t *testing.T) {
	ctx := context.Background()
	s := New(recipetest.NewDB(), "state")
	l := List{RecipeID: "busy", ListDate: "2026-12-21", RunID: "r-1", Treated: 10, Holdout: 10, Sent: 9, WrittenAt: time.Now()}
	if treated, _, sent, inLake := l.Counts(); treated != 10 || sent != 9 || inLake {
		t.Fatalf("before the lake: %d %d %v", treated, sent, inLake)
	}
	l.LakeAt, l.LakeTreated, l.LakeHoldout, l.LakeSent = "2026-12-21T10:00:00Z", 10, 10, 8
	if err := s.Put(ctx, l); err != nil {
		t.Fatal(err)
	}
	if err := s.SetMeasure(ctx, "busy", "2026-12-21", "r-1", "measuring, 0 of 28 days", "2026-12-21T10:01:00Z"); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(ctx, "busy", "2026-12-21", "r-1")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, sent, inLake := got.Counts(); sent != 8 || !inLake || got.Measure != "measuring, 0 of 28 days" {
		t.Fatalf("%+v", got)
	}
}
