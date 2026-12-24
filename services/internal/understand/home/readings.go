package home

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
)

const (
	ReadingProposed  = "proposed"
	ReadingConfirmed = "confirmed"
	ReadingRejected  = "rejected"

	MeaningNone = "none"
	MeaningGap  = "gap"

	// MinAgreement is how closely the counts of an empty column and one value of another column must match.
	MinAgreement = 0.999
	// MaxCategoryValues is the most distinct values a column may have to back a reading.
	MaxCategoryValues = 50
)

var problemName = regexp.MustCompile(`^(errors?|warnings?|flags|problems|issues)$`)

// Reading is a column whose emptiness may mean "none" rather than a gap, with the evidence and the person's answer.
type Reading struct {
	Dataset, Column, Reason, State string
	Empty                          int64
	// Named is true when the column's own name backs the reading, such as errors or warnings.
	Named bool
}

func ReadingsKey(main string) string { return "READINGS#" + main }

const readingsSK = "LATEST"

func readingKey(table, column string) string { return table + ":" + column }

// ReadChoices reads the person's answers to the family's empty-means-none readings.
func ReadChoices(ctx context.Context, b BlobStore, main string) (map[string]string, error) {
	out := map[string]string{}
	if b == nil {
		return out, nil
	}
	_, err := readBlob(ctx, b, ReadingsKey(main), readingsSK, &out)
	return out, err
}

// WriteChoice keeps one answer: MeaningNone confirms the reading, MeaningGap rejects it.
func WriteChoice(ctx context.Context, b BlobStore, main, table, column, meaning string, at time.Time) error {
	if meaning != MeaningNone && meaning != MeaningGap {
		return fmt.Errorf("meaning %q: want %s or %s", meaning, MeaningNone, MeaningGap)
	}
	all, err := ReadChoices(ctx, b, main)
	if err != nil {
		return err
	}
	all[readingKey(table, column)] = meaning
	body, err := json.Marshal(all)
	if err != nil {
		return err
	}
	return b.PutBlob(ctx, ReadingsKey(main), readingsSK, body, at)
}

// ListsProblems says whether a column's name reads as a list of problems, such as errors or warnings, or as a flag a
// source writes only when something is off, such as the quality flag of a weather reading.
func ListsProblems(column string) bool {
	words := strings.Fields(strings.ToLower(strings.ReplaceAll(column, "_", " ")))
	return problemName.MatchString(plain(column)) || len(words) > 1 && (words[len(words)-1] == "flag" || words[len(words)-1] == "flags")
}

// FindReadings lists the family's columns whose emptiness reads as "none".
func FindReadings(f Family) []Reading {
	var out []Reading
	for i := range f.Members {
		m := &f.Members[i]
		for j := range m.Columns {
			if r, ok := f.readingOf(m, &m.Columns[j]); ok {
				out = append(out, r)
			}
		}
	}
	return out
}

// meansNone says whether a column's empty cells are not a gap: a confirmed reading, or a proposed one its name backs;
// a reading from another column's counts stays a gap until the person confirms it.
func (f Family) meansNone(m *Member, c *dataset.ColumnProfile) bool {
	r, ok := f.readingOf(m, c)
	return ok && (r.State == ReadingConfirmed || (r.State == ReadingProposed && r.Named))
}

func (f Family) readingOf(m *Member, c *dataset.ColumnProfile) (Reading, bool) {
	empty := c.Blanks()
	if empty == 0 || m.Rows == 0 || notCollected(*c) {
		return Reading{}, false
	}
	reason, named := fmt.Sprintf("%s lists problems, so an empty value means there were none", words(c.Name)), true
	switch blanks := c.EmptyStrings(); {
	case ListsProblems(c.Name):
	case blanks > 0 && c.NullCount > 0 && c.DistinctCount <= MaxCategoryValues:
		reason = fmt.Sprintf("%s is a code that the source already writes as a blank on %s rows, so an empty value means no code", words(c.Name), formatCount(blanks))
	default:
		reason, named = agreeingValue(m, c, empty), false
	}
	if reason == "" {
		return Reading{}, false
	}
	r := Reading{Dataset: m.Dataset, Column: c.Name, Reason: reason, State: ReadingProposed, Empty: empty, Named: named}
	switch f.Readings[readingKey(m.Dataset, c.Name)] {
	case MeaningNone:
		r.State = ReadingConfirmed
	case MeaningGap:
		r.State = ReadingRejected
	}
	return r, true
}

// agreeingValue finds a value of a category column held by the same number of rows that fill the column, or that
// leave it empty. shortcut: equal counts are evidence, not proof; a row-level check needs a gated query.
func agreeingValue(m *Member, c *dataset.ColumnProfile, empty int64) string {
	filled := m.Rows - empty
	for i := range m.Columns {
		o := &m.Columns[i]
		if o.Name == c.Name || o.DistinctCount > MaxCategoryValues {
			continue
		}
		for _, v := range o.TopValues {
			value := strings.TrimSpace(v.Value)
			switch {
			case value == "":
			case agrees(v.Count, filled):
				return fmt.Sprintf("%s is filled only where %s is %q (%s)", memberColumn(*m, c.Name), memberColumn(*m, o.Name), value, CountOf(v.Count, "row"))
			case agrees(v.Count, empty):
				return fmt.Sprintf("%s is empty where %s is %q (%s)", memberColumn(*m, c.Name), memberColumn(*m, o.Name), value, CountOf(v.Count, "row"))
			}
		}
	}
	return ""
}

func agrees(a, b int64) bool {
	return b > 0 && math.Min(float64(a), float64(b))/math.Max(float64(a), float64(b)) >= MinAgreement
}
