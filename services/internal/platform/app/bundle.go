package app

import (
	"context"
	"encoding/json"
	"fmt"
)

// BlockAppsPrefix holds uploaded block app bundles in the artifacts bucket, apart from apps/, which holds the code of
// deployed apps.
const BlockAppsPrefix = "block-apps"

// BlockBundle is the stored record of one uploaded block app bundle: the family it was uploaded to and the blocks it
// fills.
type BlockBundle struct {
	App     string     `json:"app"`
	Version string     `json:"version"`
	SHA256  string     `json:"sha256"`
	Family  string     `json:"family"`
	Blocks  []BlockApp `json:"blocks"`
}

func BundleKey(appID, sha string) string {
	return fmt.Sprintf("%s/%s/%s/bundle.zip", BlockAppsPrefix, appID, sha)
}

// BundleRecordKey is the one record a bundle had before records were kept per family; it names the last family it was
// uploaded to, so it is read only as a fallback for that family.
func BundleRecordKey(appID, sha string) string {
	return fmt.Sprintf("%s/%s/%s/manifest.json", BlockAppsPrefix, appID, sha)
}

// FindBlock is the block of the bundle that fills that block for that purpose.
func (b BlockBundle) FindBlock(block, purpose string) (BlockApp, bool) {
	m := Manifest{Provides: Provides{Blocks: b.Blocks}}
	return m.FindBlock(block, purpose)
}

// BundleFamilyKey is one family's install record of a bundle: the same bytes uploaded to two families keep two records.
func BundleFamilyKey(appID, sha, family string) string {
	return fmt.Sprintf("%s/%s/%s/families/%s.json", BlockAppsPrefix, appID, sha, family)
}

// ReadBundleRecord is a family's record of a bundle: its own record, or the bundle's single record from before records
// were kept per family when that record names the family and the same bytes. Anything else reads as not uploaded.
func ReadBundleRecord(ctx context.Context, get func(ctx context.Context, key string) ([]byte, error), appID, sha, family string) (BlockBundle, error) {
	var b BlockBundle
	raw, err := get(ctx, BundleFamilyKey(appID, sha, family))
	if err == nil {
		if err := json.Unmarshal(raw, &b); err != nil {
			return BlockBundle{}, fmt.Errorf("read the %s record of bundle %s: %w", family, appID, err)
		}
		return b, nil
	}
	legacy, lerr := get(ctx, BundleRecordKey(appID, sha))
	if lerr != nil || json.Unmarshal(legacy, &b) != nil || b.Family != family || b.SHA256 != sha {
		return BlockBundle{}, fmt.Errorf("no bundle %s %s was uploaded to %s: %w", appID, sha[:min(12, len(sha))], family, err)
	}
	return b, nil
}
