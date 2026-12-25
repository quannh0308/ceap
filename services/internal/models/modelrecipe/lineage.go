package modelrecipe

import (
	"context"
	"errors"
)

// RecordLineage files a trained model version under the data version it learned from, so the data version lists its
// models. A version that records no data version files nothing, and filing one twice is not an error.
func (s *Store) RecordLineage(ctx context.Context, r Recipe, m Model) error {
	if m.DataVersion <= 0 || r.Table == "" {
		return nil
	}
	err := s.PutLineage(ctx, Lineage{Table: r.Table, DataVersion: m.DataVersion, Ref: m.Ref, RecipeID: r.RecipeID, ModelVersion: m.Version, At: m.TrainedAt})
	if errors.Is(err, ErrExists) {
		return nil
	}
	return err
}

// VersionLineage is the other way round: what one model version was made from, each part "not recorded" when absent.
type VersionLineage struct {
	Table          string `json:"table"`
	DataVersion    string `json:"dataVersion"`
	SnapshotID     string `json:"snapshotId"`
	ManifestSHA256 string `json:"manifestSha256"`
	CodeVersion    string `json:"codeVersion"`
	JobArn         string `json:"jobArn"`
	Split          string `json:"split"`
	PackageArn     string `json:"packageArn"`
}

// LineageOfVersion reads a model version's lineage from its MODEL# record and its recipe.
func LineageOfVersion(r Recipe, m Model) VersionLineage {
	w := m.Words()
	table := r.Table
	if table == "" {
		table = NotRecorded
	}
	return VersionLineage{Table: table, DataVersion: w["dataVersion"], SnapshotID: w["snapshotId"], ManifestSHA256: w["manifestSha256"],
		CodeVersion: w["codeVersion"], JobArn: w["jobArn"], Split: w["split"], PackageArn: w["packageArn"]}
}
