package org

import (
	"context"
	"fmt"
)

type OwnerReader interface {
	GetOwner(ctx context.Context, kind, id string) (Owner, bool, error)
}

// UnitOf is the unit that owns an object, or the root unit when the object has no owner item yet. Every job start
// carries it, so a job and its spend belong to the unit of the object it works on.
func UnitOf(ctx context.Context, owners OwnerReader, kind, id string) (string, error) {
	o, found, err := owners.GetOwner(ctx, kind, id)
	if err != nil {
		return "", fmt.Errorf("read the owning unit of %s %s: %w", kind, id, err)
	}
	if !found || o.Unit == "" {
		return RootUnit, nil
	}
	return o.Unit, nil
}
