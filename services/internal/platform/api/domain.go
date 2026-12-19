package api

import (
	"context"
	"regexp"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
)

var domainPattern = regexp.MustCompile(`^[a-z][a-z_]{1,39}$`)

// SetFamilyDomain keeps the owner's choice of what the family's data is in the world and starts a rebuild of the brief.
func (s *Server) SetFamilyDomain(ctx context.Context, req gen.SetFamilyDomainRequestObject) (gen.SetFamilyDomainResponseObject, error) {
	f, _, err := s.loadFamily(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	if req.Body == nil || !domainPattern.MatchString(req.Body.Domain) {
		return nil, &dataset.FieldError{Field: "domain", Reason: "a domain is a playbook id such as city_taxi, or other"}
	}
	if s.deps.Writeup.Domains == nil {
		return gen.SetFamilyDomain501JSONResponse{NotImplementedJSONResponse: notBuilt("the domain choice")}, nil
	}
	person := s.deps.Person(ctx)
	at, err := s.deps.Writeup.Domains.SetDomain(ctx, f.ID, req.Body.Domain, person)
	if err != nil {
		return nil, err
	}
	return gen.SetFamilyDomain200JSONResponse{Domain: req.Body.Domain, SetBy: person, SetAt: at.UTC().Format(time.RFC3339)}, nil
}
