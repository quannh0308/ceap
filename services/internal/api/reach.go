package api

import (
	"context"

	"github.com/quannh0308/ceap/services/internal/access"
	"github.com/quannh0308/ceap/services/internal/brain"
	"github.com/quannh0308/ceap/services/internal/business"
)

// readReach is the caller's reach, limited to the unit a list asks for.
func readReach(ctx context.Context, unit *string) (access.Reach, error) {
	if unit == nil {
		return access.ReachOf(ctx), nil
	}
	return access.ReachOf(ctx).Within(ctx, *unit)
}

// familyReach is the reach of the unit that owns a family's main dataset; the system works for that unit when it
// mines questions, refreshes the data home or relearns the brain.
func (s *Server) familyReach(ctx context.Context, id string) (access.Reach, error) {
	return s.deps.Access.ObjectReach(ctx, access.Object{Kind: "dataset", ID: id})
}

// admitIn lets a family take a dataset the reach may use, and a hashed key only through a joinHashed grant.
func admitIn(reach access.Reach) business.Admit {
	return func(ctx context.Context, id, column string) (bool, error) {
		ok, err := reach.Keeps(ctx, "family_member", access.Object{Kind: "dataset", ID: id}, access.Use)
		if err != nil || !ok {
			return false, err
		}
		return reach.Linkable(ctx, id, column)
	}
}

// readFamilies reads the brain's family index and keeps the families whose main dataset is in reach.
func (s *Server) readFamilies(ctx context.Context, reach access.Reach, op string) ([]string, error) {
	ids, err := brain.ReadIndex(ctx, s.deps.Home.Blobs)
	if err != nil {
		return nil, err
	}
	return access.Keep(ctx, reach, op, "read", ids, func(id *string) access.Object { return access.Object{Kind: "dataset", ID: *id} })
}
