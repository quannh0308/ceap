package llm

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	MaxSampleRows    = 20
	MaxPromptChars   = 24000
	MaxMaskedLength  = 24
	MaxSafeDistinct  = 50
	SchemaToolName   = "propose_schema"
	schemaSystemText = "You label the columns of one tabular dataset. You see a column profile, at most 20 sample rows and a facts block that CEAP computed. " +
		"Masked values replace each letter with a or A and each digit with #. " +
		"Pick the entity key (one or two columns that name the subject a row is about), the time column that orders events, " +
		"the columns that hold personal data, and a meaning of at most 60 characters for each column. " +
		"Give 2 to 4 reasons: why you chose the key, the time column and the personal data, each naming the columns and the evidence. " +
		"Write the summary and the story in plain everyday words for a person who has never seen the data, as a careful analyst would explain it to a new colleague. " +
		"Work out what one row really is from the key, the repeats and the sample rows: a row is often one line of a larger record, such as one product line on an invoice, not the whole record. " +
		"story.rowNoun is that thing as a short everyday phrase, such as product line on an invoice, taxi trip or card payment. " +
		"story.about has exactly 3 points of at most 35 words: first what one row is; then who, what and where, with the counts from the facts, such as how many countries, customers and products; then the time span by month and year and the size. " +
		"story.goodFor rewords each point of facts.uses in plain everyday words, one point per use in the same order, keeping every number exactly and the template name in brackets at the end, such as (catalog-fill); never add a use that is not in facts.uses, and return an empty goodFor when facts.uses is empty. " +
		"Use only numbers that appear in the facts, copied exactly with thousands separators; never compute or round a number. " +
		"In needs, name up to 5 columns this kind of data usually has but this dataset lacks, that would let a business do more with it, and that fit what one row is here (a trip, a log line, a subscriber or an order): never a shop column such as a product category or a delivery date on data that is not a shop, and never a column a joined outside table already gives; each with what (a short noun phrase), why (one plain sentence), a snake_case column name not already in the columns, and a type of string, number, date or boolean. " +
		"In checks, go through the findings in the facts one by one (each has a kind, a column, a failing row count and example values of that column) and propose up to 10 SQL rules that explain or sharpen them, each with a plain one-sentence explain; when two findings share a cause, such as negative quantities and invoices that start with C, one expected rule names both columns. " +
		"When the example values of one finding share one shape, such as invoices that start with C, and another finding sits on the same rows, such as negative quantities, propose ONE expected rule that names both, such as quantity < 0 AND invoice LIKE 'C%', instead of two separate rules. " +
		"Use kind expected for rows that look wrong but are normal, such as quantity < 0 AND invoice LIKE 'C%' because invoices starting with C are cancellations, so their quantities are negative. " +
		"Use kind rule for a condition every valid row meets that a finding hints at, such as product codes being five digits with an optional letter while codes like POST, DOT or M are fees or notes. " +
		"A useful rule matches some rows and not others; never restate a column's min and max, never write a range every row passes, and never write a rule that no row matches. " +
		"A rule is one boolean condition using columns, literals, comparisons, LIKE, IN, IS NULL and only the functions regexp_like, length, lower, upper, trim, coalesce, abs, substr, cast and round; no subquery, no other table, no write. " +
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
	Facts   any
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
			out = append(out, '#')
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
	out := PromptInput{Columns: make([]Column, len(in.Columns)), Rows: make([][]string, len(in.Rows)), Facts: in.Facts}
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

// Count is a count CEAP computed. It goes into a prompt with thousands separators, as the facts block writes it, so
// a large count never reads as a phone number to the prompt guard.
type Count int64

func (c Count) MarshalJSON() ([]byte, error) {
	digits := strconv.FormatInt(int64(c), 10)
	sign := ""
	if c < 0 {
		sign, digits = "-", digits[1:]
	}
	var b strings.Builder
	for i, r := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	return json.Marshal(sign + b.String())
}

type PromptColumn struct {
	Name          string   `json:"name"`
	Type          string   `json:"type"`
	RowCount      Count    `json:"rowCount"`
	NullCount     Count    `json:"nullCount"`
	DistinctCount Count    `json:"distinctCount"`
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
			Name: c.Name, Type: c.Type, RowCount: Count(c.RowCount), NullCount: Count(c.NullCount), DistinctCount: Count(c.DistinctCount),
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
		Facts   any            `json:"facts,omitempty"`
		Columns []PromptColumn `json:"columns"`
		Rows    [][]string     `json:"rows"`
	}{Facts: in.Facts, Columns: DescribeColumns(masked.Columns), Rows: masked.Rows}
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
