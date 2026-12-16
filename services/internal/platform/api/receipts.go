package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"

	"github.com/quannh0308/ceap/services/internal/act/result"
)

const handOffPrefix = "handoff/"

var ErrNotReceiptsFile = errors.New("not a receipts file")

type ReceiptFileReader interface {
	OpenReceiptsFile(ctx context.Context, key string) (io.ReadCloser, error)
}

func (s *Server) CaptureReceiptsFile(ctx context.Context, key string) error {
	if !strings.HasPrefix(key, handOffPrefix) || !strings.HasSuffix(key, result.ReceiptsFileSuffix) || s.deps.ReceiptFiles == nil {
		return fmt.Errorf("receipts file %s: %w", key, ErrNotReceiptsFile)
	}
	body, err := s.deps.ReceiptFiles.OpenReceiptsFile(ctx, key)
	if err != nil {
		return fmt.Errorf("open receipts file %s: %w", key, err)
	}
	defer body.Close()
	counts, err := result.CaptureReceipts(ctx, s.buildResultDeps(), body)
	if err != nil {
		return fmt.Errorf("capture receipts file %s: %w", key, err)
	}
	slog.InfoContext(ctx, "receipts file read", "key", key, "statuses", counts.Statuses, "rejected", counts.Rejected)
	return nil
}
