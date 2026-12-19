package store

import "context"

type familyKey struct{}

// WithFamily marks a context as working for one family, so the cost ledger can name the family a spend is for.
func WithFamily(ctx context.Context, family string) context.Context {
	if family == "" {
		return ctx
	}
	return context.WithValue(ctx, familyKey{}, family)
}

// FamilyOf is the family a context works for, or "" when none is set; such spend goes to the stage line.
func FamilyOf(ctx context.Context) string {
	f, _ := ctx.Value(familyKey{}).(string)
	return f
}
