package api

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/understand/home"
	"github.com/quannh0308/ceap/services/internal/understand/writeup"
)

// listSizes is the stored size of each table as loaded, from its family's built snapshot; a table whose family has no
// snapshot yet has none.
func (s *Server) listSizes(ctx context.Context, datasets []dataset.Dataset, places map[string]home.Placement) map[string]int64 {
	out := map[string]int64{}
	snaps := s.deps.Writeup.Snapshots
	if snaps == nil || snaps.Blobs == nil {
		return out
	}
	read := map[string]bool{}
	for i := range datasets {
		family := datasets[i].ID
		if main := places[family].Main; main != "" {
			family = main
		}
		if read[family] {
			continue
		}
		read[family] = true
		if b, found, err := snaps.ReadBuilt(ctx, family); err == nil && found {
			addSizes(b, datasets, out)
		}
	}
	return out
}

// addSizes reads, from one family's built snapshot, the size of each table as loaded.
func addSizes(b writeup.Built, datasets []dataset.Dataset, out map[string]int64) {
	for i := range b.Items {
		it := &b.Items[i]
		for j := range datasets {
			name := "ds_" + datasets[j].ID
			if it.Bytes > 0 && (it.Engineer == name || strings.HasSuffix(it.Engineer, "."+name)) {
				out[datasets[j].ID] = it.Bytes
			}
		}
	}
}

// storedCopyOf is the dataset a table copies by CEAP's copy rule, read from the rule's kept result only: empty when the
// rule has not run on this version or found no copy.
func (s *Server) storedCopyOf(ctx context.Context, d *dataset.Dataset) string {
	if s.deps.Home.Blobs == nil {
		return ""
	}
	body, ok, err := s.deps.Home.Blobs.GetBlob(ctx, copyPrefix+d.ID, fmt.Sprintf("VERSION#%06d", d.Version))
	var rec copyRecord
	if err != nil || !ok || json.Unmarshal(body, &rec) != nil || !rec.Checked || rec.Copy == nil {
		return ""
	}
	return rec.Copy.Dataset
}

// describeSize fills a Data list row's size and copy, when CEAP knows them.
func (s *Server) describeSize(ctx context.Context, item *gen.DatasetSummary, d *dataset.Dataset, sizes map[string]int64) {
	if b, ok := sizes[d.ID]; ok {
		item.Bytes = &b
	}
	if c := s.storedCopyOf(ctx, d); c != "" {
		item.CopyOf = &c
	}
}
