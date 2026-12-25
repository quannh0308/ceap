package api

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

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
	// Rules is the copy rule version the check ran under; a record of an older rule is checked again.
	Rules int `json:"rules,omitempty"`
}

// copyRules is the copy rule version: 2 also finds an exact copy with the same rows, with or without a time column.
const copyRules = 2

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
	if ok && json.Unmarshal(body, &rec) == nil && rec.Checked && rec.Rules >= copyRules {
		return rec.Copy, nil
	}
	if rec.Copy, err = s.findCopyOf(ctx, t); err != nil {
		return nil, err
	}
	rec.Checked, rec.Rules = true, copyRules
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
	all, err := s.deps.Catalog.ListDatasets(ctx, access.ReachOf(ctx))
	if err != nil {
		return nil, err
	}
	mine := slices.IndexFunc(all, func(d dataset.Dataset) bool { return d.ID == t.Dataset })
	for i := range all {
		c, err := s.copyAgainst(ctx, t, &all[i], mine, all)
		if err != nil || c != nil {
			return c, err
		}
	}
	return nil, nil
}

// copyAgainst says whether t is a copy of one other dataset: a larger one by the test copy rule, or an older one with
// the same rows by the exact copy rule.
func (s *Server) copyAgainst(ctx context.Context, t business.Table, d *dataset.Dataset, mine int, all []dataset.Dataset) (*home.CopyOf, error) {
	larger := t.Time != "" && d.RowCount > t.Rows
	older := mine >= 0 && d.RowCount == t.Rows && d.CreatedAt.Before(all[mine].CreatedAt)
	if d.Status != dataset.StatusReady || d.ColumnCount < len(t.Columns) || !larger && !older {
		return nil, nil
	}
	cols, err := s.deps.Profiles.ReadProfile(ctx, d.ID, d.Version)
	if err != nil {
		return nil, err
	}
	other := business.Table{Dataset: d.ID, Rows: d.RowCount, Columns: cols}
	if c, ok := home.FindCopyOf(t, other); larger && ok {
		return &c, nil
	}
	if c, ok := home.FindExactCopy(t, other); older && ok {
		return &c, nil
	}
	return nil, nil
}
