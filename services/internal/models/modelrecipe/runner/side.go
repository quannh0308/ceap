package runner

import (
	"context"
	"errors"
	"fmt"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
)

func (r *Runner) resolve(ctx context.Context, b *BlockInput, s mr.SideInput) (any, error) {
	switch s.From {
	case mr.FromLive:
		return r.resolveLive(ctx, b)
	case mr.FromCarry:
		return b.Carry[carrySource(s)], nil
	case mr.FromStore:
		return r.resolveStore(ctx, b, s)
	case mr.FromTable:
		return map[string]string{"table": tableOf(b.Recipe, s.Name)}, nil
	case mr.FromSecret:
		return r.resolveSecret(ctx, b)
	case mr.FromApproval:
		return r.resolveApproval(ctx, b)
	case mr.FromRecipe:
		return r.resolveRecipe(b, s)
	}
	return nil, &BlockPermanent{Words: fmt.Sprintf("side input %s comes from %q, which the runner cannot read", s.Name, s.From)}
}

func carrySource(s mr.SideInput) string {
	if s.Contract == "store/1" {
		return mr.BlockStore
	}
	return s.Name
}

func tableOf(r mr.Recipe, name string) string {
	return fmt.Sprintf("ceap.ds_%s__%s_%s", r.Family, name, r.RecipeID)
}

func (r *Runner) resolveLive(ctx context.Context, b *BlockInput) (any, error) {
	live, err := r.Store.GetLive(ctx, b.Flow.RecipeID)
	if errors.Is(err, mr.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, classify(err)
	}
	return live, nil
}

func (r *Runner) resolveStore(ctx context.Context, b *BlockInput, s mr.SideInput) (any, error) {
	if s.Contract != "pairs/1" {
		return map[string]float64{"costSoFar": 0}, nil
	}
	pairs, err := r.Store.GetPairs(ctx, b.Flow.RecipeID, b.Flow.RecipeVersion)
	if err != nil {
		return nil, Stopped(fmt.Sprintf("the pairs of version %d are not stored", b.Flow.RecipeVersion), err)
	}
	return pairs, nil
}

func (r *Runner) resolveSecret(ctx context.Context, b *BlockInput) (any, error) {
	if r.Secrets == nil {
		return nil, &BlockPermanent{Words: "only the arm block's role reads the arm secret"}
	}
	if err := r.Secrets.Ensure(ctx, b.Flow.RecipeID); err != nil {
		return nil, classify(err)
	}
	secret, err := r.Secrets.Read(ctx, b.Flow.RecipeID)
	if err != nil {
		return nil, classify(err)
	}
	return secret, nil
}

func (r *Runner) resolveApproval(ctx context.Context, b *BlockInput) (any, error) {
	if b.Flow.Resume == nil {
		return nil, nil
	}
	run, err := r.Store.GetRun(ctx, b.Flow.RecipeID, b.Flow.Flow, b.Flow.Resume.RunID)
	if err != nil {
		return nil, classify(err)
	}
	if run.Approval == nil {
		return nil, nil
	}
	return run.Approval, nil
}

func (r *Runner) resolveRecipe(b *BlockInput, s mr.SideInput) (any, error) {
	if s.Name == "rateLimit" {
		return b.Recipe.RateLimit, nil
	}
	f, err := mr.Settings[mr.FilterSettings](b.Recipe.Block(mr.BlockFilter))
	if err != nil {
		return nil, &BlockPermanent{Words: "the filter block's settings cannot be read", Cause: err.Error()}
	}
	return map[string]any{"exclude": f.Exclude, "cooldownDays": f.CooldownDays}, nil
}
