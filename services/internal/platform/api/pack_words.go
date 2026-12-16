package api

import (
	"context"
	"slices"

	"github.com/quannh0308/ceap/services/internal/understand/need"
	"github.com/quannh0308/ceap/services/internal/understand/packs"
)

var contactWords = map[string][2]string{
	"bank": {"No way to reach the account holder", "Fraud check can hold a payment but not ask about it."},
}

// wordNeedsForPacks says a missing contact the way the active domain pack reads it, not as the shop's customer ask.
func (s *Server) wordNeedsForPacks(ctx context.Context, id string, needs []need.Need) ([]need.Need, error) {
	active, err := s.activePacks(ctx, id)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(active, func(p packs.Pack) bool { _, ok := contactWords[p.Name]; return ok })
	if i < 0 {
		return needs, nil
	}
	words := contactWords[active[i].Name]
	for n := range needs {
		if needs[n].ID == need.SourceTemplate+":contact" {
			needs[n].What, needs[n].Why = words[0], words[1]
		}
	}
	return needs, nil
}
