package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/quannh0308/ceap/services/internal/api/gen"
	"github.com/quannh0308/ceap/services/internal/dataset"
	"github.com/quannh0308/ceap/services/internal/model"
	"github.com/quannh0308/ceap/services/internal/program"
	"github.com/quannh0308/ceap/services/internal/store"
)

var errNotOnline = errors.New("program_not_online")

type OnlineStore interface {
	GetFeatureRow(ctx context.Context, programID, subject string) (map[string]float64, error)
	PutOnlineScore(ctx context.Context, o store.OnlineScore) error
	GetShadowState(ctx context.Context, programID string) (bool, error)
}

type RemoteModel interface {
	InvokeEndpoint(ctx context.Context, endpoint string, names []string, row map[string]float64) (float64, error)
}

type OnlineScorer struct {
	Programs  ProgramReader
	Registry  ChampionReader
	Champions *ChampionCache
	Store     OnlineStore
	Remote    RemoteModel
	Now       func() time.Time
}

func (o *OnlineScorer) ScoreRecord(ctx context.Context, programID string, r gen.ScoreRequest) (gen.OnlineScore, error) {
	rank, err := o.readRank(ctx, programID)
	if err != nil {
		return gen.OnlineScore{}, err
	}
	if rank == nil || !rank.Online() {
		return gen.OnlineScore{}, &dataset.FieldError{Field: "rank.serving", Reason: fmt.Sprintf("program %s is not served online: %v", programID, errNotOnline)}
	}
	lookup, err := o.Store.GetFeatureRow(ctx, programID, r.Subject)
	if err != nil {
		return gen.OnlineScore{}, err
	}
	score, version, cold, err := o.scoreWithChampion(ctx, rank.Model, lookup, readRecord(r))
	if err != nil {
		return gen.OnlineScore{}, err
	}
	shadow, err := o.Store.GetShadowState(ctx, programID)
	if err != nil {
		return gen.OnlineScore{}, err
	}
	out := store.OnlineScore{Program: programID, Subject: r.Subject, Score: score, ModelVersion: version, Shadow: shadow, ColdSubject: cold, At: o.Now()}
	if err := o.Store.PutOnlineScore(ctx, out); err != nil {
		return gen.OnlineScore{}, err
	}
	return gen.OnlineScore{Subject: r.Subject, Score: score, ModelVersion: version, Shadow: shadow, ColdSubject: cold}, nil
}

func (o *OnlineScorer) readRank(ctx context.Context, programID string) (*program.Rank, error) {
	v, err := o.Programs.GetLatestProgram(ctx, programID)
	if errors.Is(err, program.ErrProgramNotFound) {
		return nil, fmt.Errorf("score %s: %w", programID, dataset.ErrNotFound)
	}
	if err != nil {
		return nil, err
	}
	b, problems := program.ParseBundle([]byte(v.SpecYAML), []byte(v.GapsSQL))
	if len(problems) > 0 {
		return nil, fmt.Errorf("score %s: %w", programID, &program.ProblemsError{Problems: problems})
	}
	return b.Spec.Rank, nil
}

func readRecord(r gen.ScoreRequest) map[string]float64 {
	if r.Record == nil {
		return nil
	}
	return *r.Record
}

func (o *OnlineScorer) scoreWithChampion(ctx context.Context, name string, lookup, record map[string]float64) (score float64, version int, cold bool, err error) {
	champ, found, readErr := o.Registry.GetChampion(ctx, name)
	if readErr != nil || !found {
		return 0, 0, false, fmt.Errorf("read champion of %s: %w", name, errors.Join(readErr, model.ErrModelNotFound))
	}
	if champ.Endpoint != "" {
		names := slices.Sorted(maps.Keys(mergeKeys(lookup, record)))
		row, isCold := model.MergeFeatures(names, lookup, record)
		score, err = o.invokeTwice(ctx, champ.Endpoint, names, row)
		return score, champ.Version, isCold, err
	}
	e, v, err := o.Champions.Read(ctx, name)
	if err != nil {
		return 0, 0, false, err
	}
	row, isCold := model.MergeFeatures(e.Features, lookup, record)
	return e.Predict(row), v, isCold, nil
}

func mergeKeys(a, b map[string]float64) map[string]float64 {
	out := maps.Clone(a)
	if out == nil {
		out = map[string]float64{}
	}
	maps.Copy(out, b)
	return out
}

func (o *OnlineScorer) invokeTwice(ctx context.Context, endpoint string, names []string, row map[string]float64) (float64, error) {
	if o.Remote == nil {
		return 0, fmt.Errorf("score on endpoint %s: no serverless client: %w", endpoint, model.ErrModelNotFound)
	}
	score, err := o.Remote.InvokeEndpoint(ctx, endpoint, names, row)
	if err == nil {
		return score, nil
	}
	score, err = o.Remote.InvokeEndpoint(ctx, endpoint, names, row)
	if err != nil {
		return 0, fmt.Errorf("score on endpoint %s after one retry: %w", endpoint, err)
	}
	return score, nil
}
