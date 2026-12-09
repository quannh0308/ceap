package llm

import (
	"fmt"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

var (
	plantedEmail  = rapid.StringMatching(`[b-z]{3,8}\.[b-z]{2,6}@[b-z]{3,8}\.(com|org|net)`)
	plantedPhone  = rapid.StringMatching(`\+[1-8][0-8]{2} [0-8]{3} [0-8]{4,6}`)
	plantedString = rapid.StringMatching(`[b-zB-Z]{3,8}[0-8]{1,4}[b-zB-Z0-8]{0,8}`)
	planted       = rapid.OneOf(plantedEmail, plantedPhone, plantedString)
	safeValue     = rapid.SampledFrom([]string{"red", "blue", "green", "yes", "no"})
)

type plantedTable struct {
	input  PromptInput
	values []string
}

func drawColumn(t *rapid.T, i int) (c Column, kind string) {
	kind = rapid.SampledFrom([]string{"safe", "pii", "unsafe", "pii_numeric"}).Draw(t, "kind")
	c = Column{Name: fmt.Sprintf("c%d", i), Type: "string", RowCount: 100, DistinctCount: 100}
	switch kind {
	case "safe":
		c.Safe, c.DistinctCount = true, 5
		c.TopValues = []string{safeValue.Draw(t, "top")}
	case "pii":
		c.PII, c.Safe, c.DistinctCount = true, rapid.Bool().Draw(t, "safeFlag"), 5
	case "pii_numeric":
		c.PII, c.Type = true, "bigint"
	}
	return c, kind
}

func drawTable(t *rapid.T) plantedTable {
	width := rapid.IntRange(1, 8).Draw(t, "width")
	height := rapid.IntRange(0, MaxSampleRows).Draw(t, "height")
	var table plantedTable
	kinds := make([]string, width)
	for i := range width {
		c, kind := drawColumn(t, i)
		kinds[i] = kind
		if kind != "safe" {
			v := planted.Draw(t, "planted")
			c.Min, c.Max, c.TopValues = &v, &v, []string{v}
			table.values = append(table.values, v)
		}
		table.input.Columns = append(table.input.Columns, c)
	}
	for range height {
		row := make([]string, width)
		for i, kind := range kinds {
			row[i] = safeValue.Draw(t, "cell")
			if kind != "safe" {
				row[i] = planted.Draw(t, "cell")
				table.values = append(table.values, row[i])
			}
		}
		table.input.Rows = append(table.input.Rows, row)
	}
	return table
}

func TestBuildSchemaPromptNeverLeaksAPlantedValue(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		table := drawTable(t)
		p, err := BuildSchemaPrompt(table.input)
		if err != nil {
			t.Fatalf("build prompt: %v", err)
		}
		whole := p.System + p.User
		for _, v := range table.values {
			if strings.Contains(whole, v) {
				t.Fatalf("prompt contains planted value %q", v)
			}
		}
	})
}
