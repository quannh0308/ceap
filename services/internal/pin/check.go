package pin

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

var (
	unstable   = regexp.MustCompile(`(?i)\b(now|rand|random)\s*\(|\bcurrent_(date|timestamp)\b`)
	writes     = regexp.MustCompile(`(?i)\b(insert|update|delete|merge|create|drop|alter|grant|revoke|truncate|unload|optimize|vacuum|msck)\b`)
	tokens     = regexp.MustCompile(`"[^"]*"|[A-Za-z_][A-Za-z0-9_]*|\(|\)|'[^']*'`)
	countsOnly = []string{"count", "approx_distinct"}
)

// Check refuses SQL that would not give the same number again or that could show a personal value.
// A personal column may appear only inside count() or approx_distinct(), so no pin ever stores one of its values.
func Check(sql string, personal []string) error {
	if unstable.MatchString(stripStrings(sql)) {
		return fmt.Errorf("%w: the SQL reads the clock or a random number, so it would not give the same result again", ErrRefused)
	}
	if err := ReadOnly(sql); err != nil {
		return err
	}
	var frames []string
	last := ""
	for _, t := range tokens.FindAllString(sql, -1) {
		switch t {
		case "(":
			frames, last = append(frames, last), ""
			continue
		case ")":
			frames, last = frames[:max(0, len(frames)-1)], ""
			continue
		}
		last = strings.ToLower(strings.Trim(t, `"`))
		if slices.Contains(personal, last) && !slices.ContainsFunc(frames, func(f string) bool { return slices.Contains(countsOnly, f) }) {
			return fmt.Errorf("%w: %s is personal and may only be counted", ErrRefused, last)
		}
	}
	return nil
}

// ReadOnly refuses any statement that is not one SELECT or WITH query.
func ReadOnly(sql string) error {
	s := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(sql), ";"))
	lower := strings.ToLower(s)
	if !strings.HasPrefix(lower, "select") && !strings.HasPrefix(lower, "with") {
		return fmt.Errorf("%w: only a SELECT query can be pinned", ErrRefused)
	}
	if strings.Contains(s, ";") || writes.MatchString(stripStrings(s)) {
		return fmt.Errorf("%w: the SQL must read only", ErrRefused)
	}
	return nil
}

var quoted = regexp.MustCompile(`'[^']*'|"[^"]*"`)

func stripStrings(s string) string { return quoted.ReplaceAllString(s, "''") }

var datasetTable = regexp.MustCompile(`"ds_([a-z0-9_]+)"`)

// AtSnapshots rewrites each dataset table to read the snapshot the pin stored, so a rerun reads the same rows.
func AtSnapshots(sql string, reads []Read) string {
	snap := map[string]string{}
	for _, r := range reads {
		if r.Snapshot != "" {
			snap[r.Dataset] = r.Snapshot
		}
	}
	return datasetTable.ReplaceAllStringFunc(sql, func(m string) string {
		id := datasetTable.FindStringSubmatch(m)[1]
		if s, ok := snap[id]; ok {
			return m + " FOR VERSION AS OF " + s
		}
		return m
	})
}
