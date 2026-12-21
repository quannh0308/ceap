package domain

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/playbook"
	"github.com/quannh0308/ceap/services/internal/understand/askceap"
)

const (
	DomainPrefix   = "DOMAIN#"
	PracticePrefix = "PRACTICE#"
	OwnerSK        = "OWNER"
	LatestSK       = "LATEST"
	StateSK        = "STATE#"
)

// BlobStore keeps one JSON document per key.
type BlobStore interface {
	PutBlob(ctx context.Context, pk, sk string, body []byte, at time.Time) error
	GetBlob(ctx context.Context, pk, sk string) (body []byte, found bool, err error)
}

// Rebuilder writes the brief of a family again; the composer does.
type Rebuilder interface {
	Compose(ctx context.Context, family string) error
}

// Record is what the domain step stored for one family state: the pick and the practice states.
type Record struct {
	Pick      Pick            `json:"pick"`
	Practices []PracticeState `json:"practices"`
	At        string          `json:"at"`
}

// Store keeps the owner's choice and one record per family state, with the latest one under LATEST.
type Store struct {
	Blobs   BlobStore
	Rebuild Rebuilder
	Now     func() time.Time
}

func putJSON(ctx context.Context, b BlobStore, pk, sk string, v any, at time.Time) error {
	body, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return b.PutBlob(ctx, pk, sk, body, at)
}

func getJSON[T any](ctx context.Context, b BlobStore, pk, sk string) (v T, found bool, err error) {
	body, found, err := b.GetBlob(ctx, pk, sk)
	if err != nil || !found {
		return v, false, err
	}
	if err := json.Unmarshal(body, &v); err != nil {
		return v, false, fmt.Errorf("read %s/%s: %w", pk, sk, err)
	}
	return v, true, nil
}

// SetDomain keeps the owner's domain choice of a family across versions and rebuilds its brief.
func (s *Store) SetDomain(ctx context.Context, family, domain, person string) (time.Time, error) {
	if _, ok := playbook.Find(domain); !ok && domain != Other {
		return time.Time{}, &dataset.FieldError{Field: "domain", Reason: fmt.Sprintf("%q is not a playbook domain or other", domain)}
	}
	at := s.Now().UTC()
	c := Choice{Domain: domain, Person: person, At: at.Format(time.RFC3339)}
	if err := putJSON(ctx, s.Blobs, DomainPrefix+family, OwnerSK, c, at); err != nil {
		return time.Time{}, fmt.Errorf("keep the domain of %s: %w", family, err)
	}
	if s.Rebuild != nil {
		if err := s.Rebuild.Compose(ctx, family); err != nil {
			return time.Time{}, fmt.Errorf("rebuild the brief of %s: %w", family, err)
		}
	}
	return at, nil
}

// ReadOwner is the owner's domain choice, if any.
func (s *Store) ReadOwner(ctx context.Context, family string) (*Choice, error) {
	c, found, err := getJSON[Choice](ctx, s.Blobs, DomainPrefix+family, OwnerSK)
	if err != nil || !found {
		return nil, err
	}
	return &c, nil
}

// Write stores the record of a family state and points LATEST at it.
func (s *Store) Write(ctx context.Context, r *Record) error {
	at := s.Now().UTC()
	r.At = at.Format(time.RFC3339)
	pk := DomainPrefix + r.Pick.Family
	if err := putJSON(ctx, s.Blobs, pk, StateSK+r.Pick.State, r, at); err != nil {
		return fmt.Errorf("store the domain of %s: %w", r.Pick.Family, err)
	}
	return putJSON(ctx, s.Blobs, pk, LatestSK, r, at)
}

// Read is the record of one family state, or the latest when state is empty.
func (s *Store) Read(ctx context.Context, family, state string) (Record, bool, error) {
	sk := LatestSK
	if state != "" {
		sk = StateSK + state
	}
	return getJSON[Record](ctx, s.Blobs, DomainPrefix+family, sk)
}

// Step is the whole domain step of one family state: the owner's choice, the pick, the practice checks, the stored
// record and the practice knowledge entries.
type Step struct {
	Picker    *Picker
	Checker   *Checker
	Store     *Store
	Knowledge askceap.Knowledge
}

// Run picks the domain, checks its practices and stores both; an unchanged state is read back, not run again.
func (s *Step) Run(ctx context.Context, in *Input, checks *CheckInput, meta askceap.Meta) (Record, error) {
	if in.Owner == nil {
		owner, err := s.Store.ReadOwner(ctx, in.Family)
		if err != nil {
			return Record{}, err
		}
		in.Owner = owner
	}
	if old, found, err := s.Store.Read(ctx, in.Family, in.State); err != nil || (found && sameOwner(old.Pick, in.Owner) && old.Pick.Format == PickFormat) {
		return old, err
	}
	pick, err := s.Picker.PickDomain(ctx, in)
	if err != nil {
		return Record{}, err
	}
	checks.Pick = pick
	states, err := s.Checker.CheckPractices(ctx, checks)
	if err != nil {
		return Record{}, err
	}
	r := Record{Pick: pick, Practices: states}
	if err := s.Store.Write(ctx, &r); err != nil {
		return Record{}, err
	}
	if s.Knowledge == nil || len(states) == 0 {
		return r, nil
	}
	return r, s.Knowledge.Write(ctx, PracticeEntries(meta, states))
}

func sameOwner(p Pick, owner *Choice) bool {
	if owner == nil {
		return p.How != StateOwner
	}
	return p.How == StateOwner && p.Domain == owner.Domain
}
