package api

import (
	"context"

	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

// modelIssues are the milestone 51 checks of CEAP's own model choices: backend, winner, endpoint, parity and
// resources. Lane Q builds them; until then they find nothing.
func (s *Server) modelIssues(_ context.Context, _ home.Family) []gen.QualityIssue {
	return nil
}
