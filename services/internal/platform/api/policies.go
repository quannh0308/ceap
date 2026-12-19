package api

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/store"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
)

// GetPeakFeePolicy is the owner's peak fee policy of a family; a family with none answers 404, and then no push names a fee.
func (s *Server) GetPeakFeePolicy(ctx context.Context, req gen.GetPeakFeePolicyRequestObject) (gen.GetPeakFeePolicyResponseObject, error) {
	f, _, err := s.loadFamily(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	p, err := s.peakFee(ctx, f.ID)
	if err != nil {
		return nil, err
	}
	if p == nil {
		return gen.GetPeakFeePolicy404JSONResponse{NotFoundJSONResponse: gen.NotFoundJSONResponse{Code: "not_found", Message: "no peak fee policy is set"}}, nil
	}
	return gen.GetPeakFeePolicy200JSONResponse(convertPeakFee(*p)), nil
}

// SetPeakFeePolicy keeps the owner's peak fee policy of a family, with who set it and when. CEAP never computes a fee:
// a push names one only where this policy covers its zone and hour.
func (s *Server) SetPeakFeePolicy(ctx context.Context, req gen.SetPeakFeePolicyRequestObject) (gen.SetPeakFeePolicyResponseObject, error) {
	f, _, err := s.loadFamily(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	if s.deps.Home.Blobs == nil {
		return nil, ErrBriefStoreMissing
	}
	if req.Body == nil {
		return nil, &dataset.FieldError{Field: "policy", Reason: "a peak fee policy body is required"}
	}
	p := readPeakFee(*req.Body)
	if err := p.Validate(); err != nil {
		return nil, &dataset.FieldError{Field: "policy", Reason: err.Error()}
	}
	now := s.deps.Now()
	p.SetBy, p.SetAt = s.deps.Person(ctx), now.UTC().Format(time.RFC3339)
	body, err := json.Marshal(p)
	if err != nil {
		return nil, fmt.Errorf("encode the peak fee policy of %s: %w", f.ID, err)
	}
	if err := store.NewPolicies(s.deps.Home.Blobs).PutPeakFee(ctx, f.ID, body, now); err != nil {
		return nil, err
	}
	return gen.SetPeakFeePolicy200JSONResponse(convertPeakFee(p)), nil
}

// peakFee is the family's peak fee policy, or nil when none is set or the stage keeps no blobs.
func (s *Server) peakFee(ctx context.Context, family string) (*cube.PeakFee, error) {
	if s.deps.Home.Blobs == nil {
		return nil, nil
	}
	body, ok, err := store.NewPolicies(s.deps.Home.Blobs).GetPeakFee(ctx, family)
	if err != nil || !ok {
		return nil, err
	}
	var p cube.PeakFee
	if err := json.Unmarshal(body, &p); err != nil {
		return nil, fmt.Errorf("decode the peak fee policy of %s: %w", family, err)
	}
	return &p, nil
}

func readPeakFee(b gen.PeakFeePolicy) cube.PeakFee {
	p := cube.PeakFee{Zones: b.Zones, Hours: b.Hours, Amount: b.Amount, Currency: b.Currency}
	if b.From != nil {
		p.From = b.From.String()
	}
	if b.To != nil {
		p.To = b.To.String()
	}
	return p
}

func convertPeakFee(p cube.PeakFee) gen.PeakFeePolicy {
	out := gen.PeakFeePolicy{Zones: p.Zones, Hours: p.Hours, Amount: p.Amount, Currency: p.Currency}
	out.From, out.To = policyDate(p.From), policyDate(p.To)
	return out
}

func policyDate(day string) *openapi_types.Date {
	t, err := time.Parse(time.DateOnly, day)
	if err != nil {
		return nil
	}
	return &openapi_types.Date{Time: t}
}
