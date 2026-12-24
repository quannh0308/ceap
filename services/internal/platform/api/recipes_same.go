package api

import (
	"context"
	"strings"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

// sameTitleKept finds, for any family, the recipes that repeat the title and purpose of another one a person still
// lists, and says which one CEAP keeps listed for each: a live one before one that is not live, else the first made.
// The list and the Pipeline fold the others away by default, so one purpose reads once. Test work and recipes a
// person hid are left out.
func sameTitleKept(ctx context.Context, d RecipeDeps, f home.Family, list []mr.Summary) map[string]string {
	out := map[string]string{}
	for _, g := range sameTitleGroups(f, list) {
		keep := keptOf(ctx, d, g)
		for _, r := range g {
			if r.RecipeID != keep {
				out[r.RecipeID] = keep
			}
		}
	}
	return out
}

// sameTitleGroups are the groups of two or more listed recipes that share a title and a purpose, in list order.
func sameTitleGroups(f home.Family, list []mr.Summary) [][]mr.Summary {
	groups := map[string][]mr.Summary{}
	var order []string
	for _, r := range list {
		if r.Hidden || isTestRecipe(r.RecipeID, r.Title) {
			continue
		}
		k := strings.ToLower(strings.TrimSpace(plainTitle(f, r.Title))) + "#" + r.Purpose
		if groups[k] == nil {
			order = append(order, k)
		}
		groups[k] = append(groups[k], r)
	}
	var out [][]mr.Summary
	for _, k := range order {
		if len(groups[k]) > 1 {
			out = append(out, groups[k])
		}
	}
	return out
}

// keptOf is the recipe of a group CEAP keeps listed: the first live one, else the first made.
func keptOf(ctx context.Context, d RecipeDeps, g []mr.Summary) string {
	for _, r := range g {
		if _, err := d.Store.GetLive(ctx, r.RecipeID); err == nil {
			return r.RecipeID
		}
	}
	return g[0].RecipeID
}
