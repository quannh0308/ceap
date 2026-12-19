package store

import (
	"context"
	"time"
)

const (
	policyPrefix = "POLICY#"
	// PeakFeeSK is the sort key of a family's peak fee policy.
	PeakFeeSK = "PEAK_FEE"
)

// PolicyBlobs is the blob store the policies are kept in.
type PolicyBlobs interface {
	PutBlob(ctx context.Context, pk, sk string, body []byte, at time.Time) error
	GetBlob(ctx context.Context, pk, sk string) (body []byte, found bool, err error)
}

// Policies keeps the owner's policies of a family, one JSON document each, as POLICY#<family> / <policy>.
type Policies struct {
	blobs PolicyBlobs
}

func NewPolicies(blobs PolicyBlobs) *Policies { return &Policies{blobs: blobs} }

func (s *Policies) PutPeakFee(ctx context.Context, family string, body []byte, at time.Time) error {
	return s.blobs.PutBlob(ctx, policyPrefix+family, PeakFeeSK, body, at)
}

func (s *Policies) GetPeakFee(ctx context.Context, family string) (body []byte, found bool, err error) {
	return s.blobs.GetBlob(ctx, policyPrefix+family, PeakFeeSK)
}
