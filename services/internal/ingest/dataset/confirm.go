package dataset

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/quannh0308/ceap/services/internal/platform/llm"
)

var (
	ErrNotLatest = errors.New("dataset version is not the latest")
	ErrNoActor   = errors.New("the request has no token subject")
)

type Confirmation struct {
	ID         string
	Version    int
	EntityKey  []string
	TimeColumn string
	PIIColumns []string
	// Meanings nil keeps the proposed meanings; an empty map clears them.
	Meanings map[string]string
}

func ConfirmSchema(ctx context.Context, repo Repository, profiles ProfileReader, req Confirmation, actor string, now time.Time) (Schema, error) {
	if actor == "" {
		return Schema{}, ErrNoActor
	}
	latest, err := ReadDataset(ctx, repo, req.ID)
	if err != nil {
		return Schema{}, err
	}
	if req.Version != latest.Version {
		return Schema{}, &StatusError{ID: req.ID, Version: latest.Version, Status: latest.Status, Err: ErrNotLatest}
	}
	if latest.Status != StatusReady {
		return Schema{}, &StatusError{ID: req.ID, Version: latest.Version, Status: latest.Status, Err: ErrNotReady}
	}
	cols, err := profiles.ReadProfile(ctx, req.ID, req.Version)
	if err != nil {
		return Schema{}, fmt.Errorf("confirm schema %s version %d: %w", req.ID, req.Version, err)
	}
	if err := ValidateConfirmation(req, cols); err != nil {
		return Schema{}, err
	}
	s := Schema{
		Status: SchemaConfirmed, Source: latest.Schema.Source, EntityKey: req.EntityKey, TimeColumn: req.TimeColumn,
		PIIColumns: req.PIIColumns, Personal: keepConfirmedPersonal(latest.Schema.Personal, req.PIIColumns), Meanings: req.Meanings, Reasons: latest.Schema.Reasons, Summary: latest.Schema.Summary,
		About: latest.Schema.About, GoodFor: latest.Schema.GoodFor, RowNoun: latest.Schema.RowNoun,
		ConfirmedBy: actor, ConfirmedAt: now.UTC().Truncate(time.Second),
	}
	if s.Meanings == nil {
		s.Meanings = maps.Clone(latest.Schema.Meanings)
	}
	if s.Source == "" {
		s.Source = SourceUser
	}
	if err := repo.PutSchema(ctx, req.ID, req.Version, s); err != nil {
		return Schema{}, fmt.Errorf("confirm schema %s version %d: %w", req.ID, req.Version, err)
	}
	return s, nil
}

func ValidateConfirmation(req Confirmation, cols []ColumnProfile) error {
	types := map[string]string{}
	for n := range cols {
		c := &cols[n]
		types[c.Name] = c.Type
	}
	findUnknown := func(names []string) string {
		i := slices.IndexFunc(names, func(n string) bool { _, ok := types[n]; return !ok })
		if i < 0 {
			return ""
		}
		return names[i]
	}
	switch {
	case len(req.EntityKey) == 0 || len(req.EntityKey) > MaxKeyColumns:
		return &FieldError{Field: "entityKey", Reason: "must name 1 or 2 columns"}
	case findUnknown(req.EntityKey) != "":
		return &FieldError{Field: "entityKey", Reason: "unknown column " + findUnknown(req.EntityKey)}
	case req.TimeColumn == "" && hasDateColumn(types):
		return &FieldError{Field: "timeColumn", Reason: "must name a column when the data has a timestamp or date column"}
	case req.TimeColumn != "" && !IsTimeType(types[req.TimeColumn]) && types[req.TimeColumn] != "bigint":
		return &FieldError{Field: "timeColumn", Reason: "must name a timestamp, date or bigint column"}
	case findUnknown(req.PIIColumns) != "":
		return &FieldError{Field: "piiColumns", Reason: "unknown column " + findUnknown(req.PIIColumns)}
	}
	for name, meaning := range req.Meanings {
		if _, ok := types[name]; !ok {
			return &FieldError{Field: "meanings", Reason: "unknown column " + name}
		}
		if utf8.RuneCountInString(meaning) > llm.MaxMeaningLength || llm.CleanText(meaning, llm.MaxMeaningLength) != meaning {
			return &FieldError{Field: "meanings", Reason: name + " must be plain text of at most 60 characters"}
		}
	}
	return nil
}

// IsTimeType reports whether a profiled column type holds dates or times, with or without a zone.
func IsTimeType(t string) bool {
	return t == "timestamp" || t == "timestamp_ntz" || t == "date"
}

func hasDateColumn(types map[string]string) bool {
	for _, t := range types {
		if IsTimeType(t) {
			return true
		}
	}
	return false
}
