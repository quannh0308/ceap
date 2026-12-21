package api

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

const (
	personalRulesPrefix = "PERSONALRULES#"
	// personalRules is the rule set a member's tags were revised under; a change to the rules revises them again.
	personalRules = 1
)

// revisePersonalTags drops, once per member version and rule set, the personal tags CEAP gave on its own that the
// current rules do not keep, so a flag, a category or a length tagged by an older rule stops reading as personal.
func (s *Server) revisePersonalTags(ctx context.Context, f home.Family) {
	if s.deps.Profiles == nil || s.deps.Datasets == nil || s.deps.Home.Blobs == nil {
		return
	}
	for _, m := range familyVersions(f) {
		if err := s.revisePersonalOf(ctx, m); err != nil {
			slog.WarnContext(ctx, "revising the personal tags failed", "dataset", m.dataset, "version", m.version, "error", err)
		}
	}
}

func (s *Server) revisePersonalOf(ctx context.Context, m memberVersion) error {
	pk, sk := personalRulesPrefix+m.dataset, fmt.Sprintf("V%06d#R%d", m.version, personalRules)
	var done *bool
	if err := readBlobInto(ctx, s, pk, sk, &done); err != nil || done != nil {
		return err
	}
	d, err := s.deps.Datasets.GetDatasetVersion(ctx, m.dataset, m.version)
	if err != nil {
		return err
	}
	if d.Schema.AcceptedByCEAP() && len(d.Schema.PIIColumns) > 0 {
		if err := s.reviseSchema(ctx, d); err != nil {
			return err
		}
	}
	return s.deps.Home.Blobs.PutBlob(ctx, pk, sk, []byte("true"), s.deps.Now())
}

func (s *Server) reviseSchema(ctx context.Context, d dataset.Dataset) error {
	cols, err := s.deps.Profiles.ReadProfile(ctx, d.ID, d.Version)
	if err != nil {
		return err
	}
	revised, changed := dataset.RevisePersonal(d.Schema, cols)
	if !changed {
		return nil
	}
	if err := s.deps.Datasets.PutSchema(ctx, d.ID, d.Version, revised); err != nil {
		return err
	}
	slog.InfoContext(ctx, "personal tags revised", "dataset", d.ID, "version", d.Version, "before", d.Schema.PIIColumns, "after", revised.PIIColumns)
	return nil
}
