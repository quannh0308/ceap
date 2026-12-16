package api

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/quannh0308/ceap/services/internal/prove/audit"
)

// ArchiveObjects writes copies of audit entries to the bucket with Object Lock.
type ArchiveObjects interface {
	PutArchive(ctx context.Context, key string, body []byte) error
}

type streamImage map[string]struct {
	S string `json:"S"`
}

type streamRecord struct {
	EventSource string `json:"eventSource"`
	EventName   string `json:"eventName"`
	Dynamodb    struct {
		NewImage streamImage `json:"NewImage"`
	} `json:"dynamodb"`
}

type streamEvent struct {
	Records []streamRecord `json:"Records"`
}

// ArchiveKey is where an entry's copy goes: <account>/<time>-<id>.json, from its table key.
func ArchiveKey(pk, sk string) (string, bool) {
	account, ok := strings.CutPrefix(pk, audit.Prefix)
	rest, ok2 := strings.CutPrefix(sk, audit.SortPrefix)
	at, id, ok3 := strings.Cut(rest, "#")
	if !ok || !ok2 || !ok3 || account == "" {
		return "", false
	}
	return fmt.Sprintf("%s/%s-%s.json", account, at, id), true
}

// ArchiveAudit copies each new audit entry of a stream batch to the archive bucket; other items are skipped.
func (s *Server) ArchiveAudit(ctx context.Context, raw json.RawMessage) (bool, error) {
	var e streamEvent
	if json.Unmarshal(raw, &e) != nil || len(e.Records) == 0 || e.Records[0].EventSource != "aws:dynamodb" {
		return false, nil
	}
	if s.deps.AuditArchive == nil {
		return true, nil
	}
	for _, r := range e.Records {
		img := r.Dynamodb.NewImage
		key, ok := ArchiveKey(img["pk"].S, img["sk"].S)
		if !ok || r.EventName == "REMOVE" {
			continue
		}
		if err := s.deps.AuditArchive.PutArchive(ctx, key, []byte(img["body"].S)); err != nil {
			return true, fmt.Errorf("archive %s: %w", key, err)
		}
	}
	return true, nil
}
