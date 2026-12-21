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
