package api

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/access"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

const copyPrefix = "COPYOF#"

type copyRecord struct {
	Checked bool         `json:"checked"`
	Copy    *home.CopyOf `json:"copy,omitempty"`
}

// readCopyOf says which larger dataset the family's main table is a test copy of, checked once per version and kept.
func (s *Server) readCopyOf(ctx context.Context, f home.Family) (*home.CopyOf, error) {
	if s.deps.Home.Blobs == nil || s.deps.Catalog == nil || s.deps.Profiles == nil {
		return nil, nil
	}
	t := f.Table(f.ID)
	pk, sk := copyPrefix+f.ID, fmt.Sprintf("VERSION#%06d", t.Version)
	body, ok, err := s.deps.Home.Blobs.GetBlob(ctx, pk, sk)
	if err != nil {
		return nil, err
	}
	var rec copyRecord
	if ok && json.Unmarshal(body, &rec) == nil && rec.Checked {
		return rec.Copy, nil
	}
	if rec.Copy, err = s.findCopyOf(ctx, t); err != nil {
		return nil, err
	}
	rec.Checked = true
	if body, err = json.Marshal(rec); err != nil {
		return nil, err
	}
	return rec.Copy, s.deps.Home.Blobs.PutBlob(ctx, pk, sk, body, s.deps.Now())
}

func (s *Server) convertCopyOf(ctx context.Context, f home.Family) (*gen.CopyOf, error) {
	c, err := s.readCopyOf(ctx, f)
	if err != nil || c == nil {
		return nil, err
	}
	return &gen.CopyOf{Dataset: c.Dataset, Text: c.Text}, nil
}

func (s *Server) findCopyOf(ctx context.Context, t business.Table) (*home.CopyOf, error) {
	if t.Time == "" {
		return nil, nil
	}
	all, err := s.deps.Catalog.ListDatasets(ctx, access.ReachOf(ctx))
	if err != nil {
		return nil, err
	}
	for i := range all {
		d := &all[i]
		if d.Status != dataset.StatusReady || d.RowCount <= t.Rows || d.ColumnCount < len(t.Columns) {
			continue
		}
		cols, err := s.deps.Profiles.ReadProfile(ctx, d.ID, d.Version)
		if err != nil {
			return nil, err
		}
		if c, ok := home.FindCopyOf(t, business.Table{Dataset: d.ID, Rows: d.RowCount, Columns: cols}); ok {
			return &c, nil
		}
	}
	return nil, nil
}
