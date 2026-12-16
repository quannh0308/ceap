package athenarun

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
)

// MaxRows is the most data rows any API or MCP answer may hold.
const MaxRows = 100

var (
	ErrNoLimit = errors.New("a query that returns rows needs a LIMIT")
	finalLimit = regexp.MustCompile(`(?is)\blimit\s+(\d+)\s*(?:offset\s+\d+\s*)?;?\s*$`)
)

// CheckRowLimit refuses SQL whose last clause is not a LIMIT of at most that many rows, and at most MaxRows.
func CheckRowLimit(sql string, most int) error {
	if most <= 0 || most > MaxRows {
		most = MaxRows
	}
	m := finalLimit.FindStringSubmatch(sql)
	if m == nil {
		return fmt.Errorf("%w of at most %d", ErrNoLimit, most)
	}
	n, err := strconv.Atoi(m[1])
	if err != nil || n > most {
		return fmt.Errorf("%w of at most %d, not %s", ErrNoLimit, most, m[1])
	}
	return nil
}
