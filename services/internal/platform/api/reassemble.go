package api

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/access"
	"github.com/quannh0308/ceap/services/internal/understand/business"
)

const (
	reassemblePrefix = "REASSEMBLE#"
	reassembleSK     = "LATEST"
	// StepMembers is the sweep step that mines a family's main table again, so it reads the members that came later.
	StepMembers = "members"
)

// missingMembers are the ready tables placed in the family that its main table's stored mining did not read: a table
// uploaded after the main was mined, or one the main could not reach before.
func (s *Server) missingMembers(ctx context.Context, main string) ([]string, error) {
	if s.deps.Catalog == nil {
		return nil, nil
	}
	reach := access.ReachOf(ctx)
	datasets, err := s.deps.Catalog.ListDatasets(ctx, reach)
	if err != nil {
		return nil, err
	}
	places, err := s.placeTables(ctx, reach, datasets)
	if err != nil {
		return nil, err
	}
	stored, ok, err := s.readStored(ctx, main)
	if err != nil || !ok {
		return nil, err
	}
	var out []string
	for i := range datasets {
		d := &datasets[i]
		if places[d.ID].Main != main || d.ID == main || d.Status != dataset.StatusReady || d.Schema.Status != dataset.SchemaConfirmed {
			continue
		}
		if !slices.ContainsFunc(stored.Result.Reads, func(r business.Read) bool { return r.Dataset == d.ID }) {
			out = append(out, d.ID)
		}
	}
	slices.Sort(out)
	return out, nil
}

// reassemble mines a family's main table again when its mining linked tables the older way, or when the family
// holds members its mining never read. The second runs once per set of missing members, so a member the main still
// cannot reach is not mined again every hour.
func (s *Server) reassemble(ctx context.Context, main string) (bool, error) {
	if s.deps.Home.Blobs == nil {
		return false, nil
	}
	if stored, ok, err := s.readStored(ctx, main); err != nil {
		return false, err
	} else if ok && stored.Result.LinkFormat < business.LinkFormat {
		return true, s.startMining(ctx, main)
	}
	missing, err := s.missingMembers(ctx, main)
	if err != nil || len(missing) == 0 {
		return false, err
	}
	key := strings.Join(missing, ",")
	body, found, err := s.deps.Home.Blobs.GetBlob(ctx, reassemblePrefix+main, reassembleSK)
	if err != nil {
		return false, err
	}
	var last string
	if found && json.Unmarshal(body, &last) == nil && last == key {
		return false, nil
	}
	if err := s.startMining(ctx, main); err != nil {
		return false, err
	}
	body, err = json.Marshal(key)
	if err != nil {
		return false, err
	}
	return true, s.deps.Home.Blobs.PutBlob(ctx, reassemblePrefix+main, reassembleSK, body, s.deps.Now().UTC())
}

// reassembleAfter checks, once a table's mining is stored, whether the family it now sits in is led by another table
// whose mining did not read it, and mines that main again.
func (s *Server) reassembleAfter(ctx context.Context, id string) {
	if s.deps.Catalog == nil {
		return
	}
	reach := access.ReachOf(ctx)
	datasets, err := s.deps.Catalog.ListDatasets(ctx, reach)
	if err != nil {
		return
	}
	places, err := s.placeTables(ctx, reach, datasets)
	if err != nil {
		return
	}
	if main := places[id].Main; main != "" && main != id {
		_, _ = s.reassemble(ctx, main)
	}
}
