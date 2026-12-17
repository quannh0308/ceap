package business

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/prove/readout"
)

const (
	StatusReady  = "ready"
	StatusMining = "mining"
)

type Stored struct {
	Dataset string
	Result  Result
	MinedAt time.Time
}

type Store interface {
	ReadQuestions(ctx context.Context, id string) (Stored, bool, error)
	WriteQuestions(ctx context.Context, s Stored) error
}

func IsCurrent(ctx context.Context, v Versions, s Stored) (bool, error) {
	if len(s.Result.Reads) == 0 {
		return false, nil
	}
	for _, r := range s.Result.Reads {
		all, err := v.ListDatasetVersions(ctx, r.Dataset)
		if err != nil {
			return false, fmt.Errorf("check questions of %s: %w", s.Dataset, err)
		}
		d, ok := PickReady(all)
		if !ok || d.Version != r.Version {
			return false, nil
		}
	}
	return true, nil
}

type QuestionWorder interface {
	WordQuestions(ctx context.Context, g Group, facts []Fact) error
}

func MineAndStore(ctx context.Context, src Sources, q readout.QueryRunner, all []dataset.Dataset, st Store, id string, clock func() time.Time) (Stored, error) {
	started := clock().UTC()
	g, err := LoadGroup(ctx, src, id)
	if err != nil {
		return Stored{}, err
	}
	if g, err = Discover(ctx, q, src, g, all); err != nil {
		return Stored{}, err
	}
	if g.Model, err = FindModel(ctx, src.Models, src.Programs); err != nil {
		return Stored{}, err
	}
	r, err := Mine(ctx, q, g)
	if err != nil {
		return Stored{}, err
	}
	r.Links, r.LeftOut, r.StartedAt = g.Found, g.LeftOut, started
	if r.Collected, err = FindCollected(ctx, q, src.Probes, g); err != nil {
		return Stored{}, err
	}
	if r.Roles, err = tagRoles(ctx, src.Roles, g); err != nil && r.WordingError == "" {
		r.WordingError = err.Error()
	}
	if src.Worder != nil {
		if err := src.Worder.WordQuestions(ctx, g, r.Questions); err != nil {
			r.WordingError = err.Error()
		}
	}
	s := Stored{Dataset: id, Result: r, MinedAt: clock().UTC()}
	if err := st.WriteQuestions(ctx, s); err != nil {
		return Stored{}, fmt.Errorf("store questions of %s: %w", id, err)
	}
	return s, nil
}

type RawStore interface {
	PutQuestions(ctx context.Context, id string, body []byte, minedAt time.Time) error
	GetQuestions(ctx context.Context, id string) (body []byte, minedAt time.Time, found bool, err error)
}

type JSONStore struct{ Raw RawStore }

func (j JSONStore) WriteQuestions(ctx context.Context, s Stored) error {
	body, err := json.Marshal(s.Result)
	if err != nil {
		return fmt.Errorf("encode questions of %s: %w", s.Dataset, err)
	}
	return j.Raw.PutQuestions(ctx, s.Dataset, body, s.MinedAt)
}

func (j JSONStore) ReadQuestions(ctx context.Context, id string) (Stored, bool, error) {
	body, at, ok, err := j.Raw.GetQuestions(ctx, id)
	if err != nil || !ok {
		return Stored{}, false, err
	}
	s := Stored{Dataset: id, MinedAt: at}
	if err := json.Unmarshal(body, &s.Result); err != nil {
		return Stored{}, false, fmt.Errorf("decode questions of %s: %w", id, err)
	}
	return s, true, nil
}

func tagRoles(ctx context.Context, rr RoleReader, g Group) ([]RoleTag, error) {
	if rr == nil {
		rr = RoleTagger{}
	}
	return rr.TagRoles(ctx, g)
}
