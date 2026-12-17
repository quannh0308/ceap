package home

import (
	"context"
	"errors"

	"github.com/quannh0308/ceap/services/internal/understand/business"
)

func LoadFamily(ctx context.Context, src business.Sources, id string, mined business.Result) (Family, error) {
	g, err := business.LoadGroup(ctx, src, id)
	if err != nil {
		return Family{}, err
	}
	for _, r := range mined.Reads {
		if g.Table(r.Dataset).Dataset != "" {
			continue
		}
		ok, err := src.Admits(ctx, r.Dataset, "")
		if err != nil {
			return Family{}, err
		}
		if !ok {
			continue
		}
		t, err := business.LoadTable(ctx, src, r.Dataset)
		if errors.Is(err, business.ErrNoReadyVersion) {
			continue
		}
		if err != nil {
			return Family{}, err
		}
		g.Tables = append(g.Tables, t)
	}
	g.Links, g.LeftOut = business.FindLinks(g.Tables), mined.LeftOut
	tags := mined.Roles
	if len(tags) == 0 {
		for _, t := range g.Tables {
			tags = append(tags, business.RuleRoles(t, g.Packs...)...)
		}
	}
	f := BuildFamily(g, tags)
	f.Collected = mined.Collected
	return f, nil
}
