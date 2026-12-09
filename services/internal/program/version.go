package program

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"time"
)

var (
	ErrProgramNotFound = errors.New("program not found")
	ErrVersionConflict = errors.New("another request stored this program version first")
)

type Version struct {
	ID        string
	Version   int
	Hash      string
	SpecYAML  string
	GapsSQL   string
	DatasetID string
	CreatedBy string
	CreatedAt time.Time
}

type Store interface {
	PutProgramVersion(ctx context.Context, v Version) error
	GetLatestProgram(ctx context.Context, id string) (Version, error)
	GetProgramVersion(ctx context.Context, id string, version int) (Version, error)
}

func HashBundle(b Bundle) string {
	h := sha256.New()
	h.Write([]byte(b.SpecYAML))
	h.Write([]byte{0})
	h.Write([]byte(b.GapsSQL))
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}
