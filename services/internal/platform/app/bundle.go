package app

import "fmt"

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

func BundleRecordKey(appID, sha string) string {
	return fmt.Sprintf("%s/%s/%s/manifest.json", BlockAppsPrefix, appID, sha)
}

// FindBlock is the block of the bundle that fills that block for that purpose.
func (b BlockBundle) FindBlock(block, purpose string) (BlockApp, bool) {
	m := Manifest{Provides: Provides{Blocks: b.Blocks}}
	return m.FindBlock(block, purpose)
}
