package api

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/understand/writeup"
)

// WrittenBriefs reads CEAP's brief from the composer in the API's shape; writeup.Brief carries the WrittenBrief JSON.
type WrittenBriefs struct {
	Reader interface {
		ReadWrittenBrief(ctx context.Context, family string) (writeup.Brief, bool, error)
	}
}

func (b WrittenBriefs) ReadWrittenBrief(ctx context.Context, family string) (gen.WrittenBrief, bool, error) {
	brief, found, err := b.Reader.ReadWrittenBrief(ctx, family)
	if err != nil || !found {
		return gen.WrittenBrief{}, found, err
	}
	body, err := json.Marshal(brief)
	if err != nil {
		return gen.WrittenBrief{}, false, err
	}
	var out gen.WrittenBrief
	if err := json.Unmarshal(body, &out); err != nil {
		return gen.WrittenBrief{}, false, fmt.Errorf("the brief of %s in the API's shape: %w", family, err)
	}
	return out, true, nil
}
