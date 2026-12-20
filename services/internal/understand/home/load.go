package home

import (
	"context"
	"errors"

	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/packs"
)

// ChoosePacks is the packs a family reads: the confirmed choice, else general and the pack its tables' evidence suggests, with the suggestion.
func ChoosePacks(ctx context.Context, src business.Sources, id string, mined business.Result, all map[string]packs.Pack, confirmed []string) ([]packs.Pack, packs.Suggestion, error) {
	src.Packs = nil
	g, err := loadTables(ctx, src, id, mined)
	if err != nil && !errors.Is(err, business.ErrNoReadyVersion) {
		return nil, packs.Suggestion{}, err
	}
	evidence := FamilyEvidence(g)
	sug, _ := packs.Suggest(all, evidence)
	active, err := packs.Resolve(all, packs.Choose(all, confirmed, evidence))
	return active, sug, err
}

// FamilyEvidence is every column of the group as pack suggestion reads it.
func FamilyEvidence(g business.Group) []packs.Evidence {
	var out []packs.Evidence
	for _, t := range g.Tables {
		for i := range t.Columns {
			out = append(out, packs.Evidence{Name: t.Columns[i].Name, TwoValued: t.Columns[i].DistinctCount == 2})
		}
	}
	return out
}

func LoadFamily(ctx context.Context, src business.Sources, id string, mined business.Result) (Family, error) {
	g, err := loadTables(ctx, src, id, mined)
	if err != nil {
		return Family{}, err
	}
	return buildLoaded(g, mined), nil
}

// LoadChosenFamily loads the family's tables once, chooses its packs from them and builds the family with those packs.
func LoadChosenFamily(ctx context.Context, src business.Sources, id string, mined business.Result, all map[string]packs.Pack, confirmed []string) (Family, packs.Suggestion, error) {
	src.Packs = nil
	g, err := loadTables(ctx, src, id, mined)
	if err != nil {
		return Family{}, packs.Suggestion{}, err
	}
	evidence := FamilyEvidence(g)
	sug, _ := packs.Suggest(all, evidence)
	if g.Packs, err = packs.Resolve(all, packs.Choose(all, confirmed, evidence)); err != nil {
		return Family{}, packs.Suggestion{}, err
	}
	return buildLoaded(g, mined), sug, nil
}

func buildLoaded(g business.Group, mined business.Result) Family {
	tags := business.ReviseRoles(mined.Roles)
	if len(tags) == 0 {
		for _, t := range g.Tables {
			tags = append(tags, business.RuleRoles(t, g.Packs...)...)
		}
	}
	f := BuildFamily(g, tags)
	f.Collected, f.Labels = mined.Collected, business.RefreshLeakage(g, mined.Labels)
	if f.Labels == nil {
		f.Labels = business.FindLabels(g)
	}
	return f
}

// FamilyGroup is the family's tables with these packs: the discovered tables and the tables its mining result read.
func FamilyGroup(ctx context.Context, src business.Sources, id string, mined business.Result) (business.Group, error) {
	return loadTables(ctx, src, id, mined)
}

// loadTables is the family's group: the discovered tables and the tables its mining result read.
func loadTables(ctx context.Context, src business.Sources, id string, mined business.Result) (business.Group, error) {
	g, err := business.LoadGroup(ctx, src, id)
	if err != nil {
		return business.Group{}, err
	}
	for _, r := range mined.Reads {
		if g.Table(r.Dataset).Dataset != "" {
			continue
		}
		ok, err := src.Admits(ctx, r.Dataset, "")
		if err != nil {
			return business.Group{}, err
		}
		if !ok {
			continue
		}
		t, err := business.LoadTable(ctx, src, r.Dataset)
		if errors.Is(err, business.ErrNoReadyVersion) {
			continue
		}
		if err != nil {
			return business.Group{}, err
		}
		g.Tables = append(g.Tables, t)
	}
	g.Links, g.LeftOut = business.FindLinks(g.Tables), mined.LeftOut
	return g, nil
}
