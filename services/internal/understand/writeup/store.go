package writeup

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
)

const (
	statePrefix = "STATE#"
	maxRecord   = 40 << 10
	hashChars   = 8
)

// Blobs keeps one JSON document per key; *store.Blobs is one.
type Blobs interface {
	PutBlob(ctx context.Context, pk, sk string, body []byte, at time.Time) error
	GetBlob(ctx context.Context, pk, sk string) ([]byte, bool, error)
}

// VersionReader reads the version of every table of a family now, so a reader can tell a stale brief.
type VersionReader interface {
	ReadVersions(ctx context.Context, family string) (map[string]int, error)
}

// Stored is the written brief of one family state with everything it rests on: its facts, the dropped ones, the
// model's tokens and every check result.
type Stored struct {
	Family    string         `json:"family"`
	Name      string         `json:"name"`
	State     string         `json:"state"`
	Main      MainRef        `json:"main"`
	Versions  map[string]int `json:"versions"`
	WrittenAt time.Time      `json:"writtenAt"`
	Analysed  Analysed       `json:"analysed"`
	Learnt    []Item         `json:"learnt"`
	Suggests  []Suggestion   `json:"suggests"`
	Note      string         `json:"note,omitempty"`
	Waiting   string         `json:"waiting,omitempty"`
	Facts     []Fact         `json:"facts"`
	Dropped   []Dropped      `json:"dropped,omitempty"`
	// Checked are the learnt facts whose source query the self-check ran again on the data lake.
	Checked []string `json:"checked,omitempty"`
	// SelfCheck is the self-check's rules version the brief was written under; an older one is rewritten.
	SelfCheck int `json:"selfCheck,omitempty"`
	// Unchecked are the learnt facts the self-check could not run again on the data lake, with why; they stay.
	Unchecked []Dropped             `json:"unchecked,omitempty"`
	Checks    map[string][]Rendered `json:"checks,omitempty"`
	Template  []string              `json:"template,omitempty"`
	Usage     Usage                 `json:"usage"`
	USD       float64               `json:"usd"`
}

// StateKey is the main table's version, a dot and 8 hex characters of SHA-256 over the sorted table:version pairs.
func StateKey(mainVersion int, versions map[string]int) string {
	pairs := make([]string, 0, len(versions))
	for t, v := range versions {
		pairs = append(pairs, fmt.Sprintf("%s:%d", t, v))
	}
	slices.Sort(pairs)
	sum := sha256.Sum256([]byte(strings.Join(pairs, ",")))
	return fmt.Sprintf("%d.%s", mainVersion, hex.EncodeToString(sum[:])[:hashChars])
}

func saveStored(ctx context.Context, b Blobs, s *Stored) error {
	body, err := json.Marshal(s)
	if err != nil {
		return err
	}
	if len(body) > maxRecord {
		s.Facts, s.Checks = nil, nil
		if body, err = json.Marshal(s); err != nil {
			return err
		}
	}
	pk := WriteupPrefix + s.Family
	if err := b.PutBlob(ctx, pk, statePrefix+s.State, body, s.WrittenAt); err != nil {
		return err
	}
	return b.PutBlob(ctx, pk, LatestSK, body, s.WrittenAt)
}

// Waiting is why the newest brief of a family was written before a part it reads was ready, or "" when none.
func (w *Writer) Waiting(ctx context.Context, family string) (string, error) {
	s, found, err := readStored(ctx, w.Blobs, family, LatestSK)
	if err != nil || !found {
		return "", err
	}
	return s.Waiting, nil
}

func readStored(ctx context.Context, b Blobs, family, sk string) (Stored, bool, error) {
	body, found, err := b.GetBlob(ctx, WriteupPrefix+family, sk)
	if err != nil || !found {
		return Stored{}, false, err
	}
	var s Stored
	if err := json.Unmarshal(body, &s); err != nil {
		return Stored{}, false, fmt.Errorf("decode the brief of %s: %w", family, err)
	}
	return s, true, nil
}
