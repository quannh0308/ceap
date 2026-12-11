package llm

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"unicode"
	"unicode/utf8"
)

const (
	MaxSampleRows    = 20
	MaxPromptChars   = 24000
	MaxMaskedLength  = 24
	MaxSafeDistinct  = 50
	SchemaToolName   = "propose_schema"
	schemaSystemText = "You label the columns of one tabular dataset. You see a column profile and at most 20 sample rows. " +
		"Masked values replace each letter with a or A and each digit with 9. " +
		"Pick the entity key (one or two columns that name the subject a row is about), the time column that orders events, " +
		"the columns that hold personal data, and a meaning of at most 60 characters for each column. " +
		"Give 2 to 4 reasons: why you chose the key, the time column and the personal data, each naming the columns and the evidence. " +
		"Write the summary and the story in plain words for a person who has never seen the data, as a careful analyst would explain it to a new colleague. " +
		"Work out what one row really is from the key, the repeats and the sample rows: a row is often one line of a larger record, such as one product line on an invoice, not the whole record. " +
		"In story.about say what one row is, what business or activity the data comes from, who and what it describes, and its time span by month and year and its size; " +
		"use only numbers that appear in the profile, written with thousands separators, and name how many distinct places a country or city column holds. " +
		"Keep each point short: at most 35 words. " +
		"In story.goodFor name concrete jobs the data supports, such as filling in missing values, asking people about their records, or spotting returns; ids and personal data cannot be filled in, so never suggest that. " +
		"Answer only by calling the tool " + SchemaToolName + "."
)

var (
	ErrTooManyRows   = errors.New("prompt has too many sample rows")
	ErrPromptTooLong = errors.New("prompt is too long")
)

type Column struct {
	Name, Type          string
	RowCount, NullCount int64
	DistinctCount       int64
	Min, Max, Mean      *string
	TopValues           []string
	Safe, PII           bool
}

type PromptInput struct {
	Columns []Column
	Rows    [][]string
}

type Prompt struct {
	System  string
	User    string
	Columns []string
}

func MaskValue(v string) string {
	out := make([]rune, 0, min(len(v), MaxMaskedLength))
	for _, r := range v {
		if len(out) == MaxMaskedLength {
			break
		}
		switch {
		case unicode.IsDigit(r):
			out = append(out, '9')
		case unicode.IsUpper(r):
			out = append(out, 'A')
		case unicode.IsLetter(r):
			out = append(out, 'a')
		default:
			out = append(out, r)
		}
	}
	return string(out)
}

func IsSafe(c Column) bool {
	return c.Safe && !c.PII && (c.Type == "string" || c.Type == "boolean") && c.DistinctCount <= MaxSafeDistinct
}

func MaskColumns(in PromptInput) PromptInput {
	out := PromptInput{Columns: make([]Column, len(in.Columns)), Rows: make([][]string, len(in.Rows))}
	for i, row := range in.Rows {
		out.Rows[i] = slices.Clone(row)
	}
	for i, c := range in.Columns {
		masked := maskColumn(c)
		out.Columns[i] = masked
		if IsSafe(c) {
			continue
		}
		for _, row := range out.Rows {
			if i < len(row) {
				row[i] = MaskValue(row[i])
			}
		}
	}
	return out
}

func maskColumn(c Column) Column {
	c.TopValues = slices.Clone(c.TopValues)
	switch {
	case IsSafe(c):
		return c
	case c.PII:
		c.Min, c.Max, c.Mean = nil, nil, nil
	case c.Type == "string" || c.Type == "boolean":
		c.Min, c.Max, c.Mean = maskPointer(c.Min), maskPointer(c.Max), maskPointer(c.Mean)
	}
	for i, v := range c.TopValues {
		c.TopValues[i] = MaskValue(v)
	}
	return c
}

func maskPointer(v *string) *string {
	if v == nil {
		return nil
	}
	masked := MaskValue(*v)
	return &masked
}

type PromptColumn struct {
	Name          string   `json:"name"`
	Type          string   `json:"type"`
	RowCount      int64    `json:"rowCount"`
	NullCount     int64    `json:"nullCount"`
	DistinctCount int64    `json:"distinctCount"`
	Min           *string  `json:"min,omitempty"`
	Max           *string  `json:"max,omitempty"`
	Mean          *string  `json:"mean,omitempty"`
	TopValues     []string `json:"topValues,omitempty"`
	Masked        bool     `json:"masked"`
}

func DescribeColumns(masked []Column) []PromptColumn {
	out := make([]PromptColumn, len(masked))
	for i, c := range masked {
		out[i] = PromptColumn{
			Name: c.Name, Type: c.Type, RowCount: c.RowCount, NullCount: c.NullCount, DistinctCount: c.DistinctCount,
			Min: c.Min, Max: c.Max, Mean: c.Mean, TopValues: c.TopValues, Masked: !IsSafe(c),
		}
	}
	return out
}

func BuildSchemaPrompt(in PromptInput) (Prompt, error) {
	if len(in.Rows) > MaxSampleRows {
		return Prompt{}, fmt.Errorf("build schema prompt: %d rows: %w", len(in.Rows), ErrTooManyRows)
	}
	masked := MaskColumns(in)
	body := struct {
		Columns []PromptColumn `json:"columns"`
		Rows    [][]string     `json:"rows"`
	}{Columns: DescribeColumns(masked.Columns), Rows: masked.Rows}
	names := make([]string, len(masked.Columns))
	for i, c := range masked.Columns {
		names[i] = c.Name
	}
	user, err := json.Marshal(body)
	if err != nil {
		return Prompt{}, fmt.Errorf("build schema prompt: %w", err)
	}
	p := Prompt{System: schemaSystemText, User: string(user), Columns: names}
	if n := utf8.RuneCountInString(p.System) + utf8.RuneCountInString(p.User); n > MaxPromptChars {
		return Prompt{}, fmt.Errorf("build schema prompt: %d characters: %w", n, ErrPromptTooLong)
	}
	return p, nil
}
