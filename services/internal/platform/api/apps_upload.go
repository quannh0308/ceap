package api

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"path"
	"regexp"
	"strings"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/app"
)

const (
	maxBundleBytes = 4 << 20
	maxEntryBytes  = 256 << 10
)

// runDef is what an entry must define: the loader calls run(rows, ctx) and nothing else.
var runDef = regexp.MustCompile(`(?m)^def run\(`)

func (s *Server) uploadBlockApp(ctx context.Context, req gen.UploadFamilyAppRequestObject) (gen.UploadFamilyAppResponseObject, error) {
	if s.deps.PinObjects == nil {
		return gen.UploadFamilyApp501JSONResponse{NotImplementedJSONResponse: notBuilt("the app upload")}, nil
	}
	if req.Body == nil {
		return nil, &dataset.FieldError{Field: "body", Reason: "send the app bundle as a zip"}
	}
	raw, err := io.ReadAll(io.LimitReader(req.Body, maxBundleBytes+1))
	if err != nil {
		return nil, err
	}
	b, err := CheckBundle(req.Id, raw)
	if err != nil {
		return nil, err
	}
	if err := probeEndpointBundle(ctx, b); err != nil {
		return nil, err
	}
	if err := s.deps.PinObjects.PutObject(ctx, app.BundleKey(b.App, b.SHA256), raw); err != nil {
		return nil, err
	}
	record, _ := json.Marshal(b)
	if err := s.deps.PinObjects.PutObject(ctx, app.BundleFamilyKey(b.App, b.SHA256, b.Family), record); err != nil {
		return nil, err
	}
	blocks := make([]string, 0, len(b.Blocks))
	for _, x := range b.Blocks {
		blocks = append(blocks, x.Block)
	}
	return gen.UploadFamilyApp200JSONResponse{App: b.App, Sha256: b.SHA256, Blocks: &blocks}, nil
}

// CheckBundle is the upload check: a zip under 4 MB (it fits a Lambda request once base64 encoded) with no path
// outside its folder, a contract 2 manifest that provides blocks only and names no host, and an entry per block that
// defines run(rows, ctx). It runs no code; the contract check on real rows runs in the experiment flow.
func CheckBundle(family string, raw []byte) (app.BlockBundle, error) {
	if len(raw) > maxBundleBytes {
		return app.BlockBundle{}, bundleRefusal("the bundle is over 4 MB")
	}
	z, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return app.BlockBundle{}, bundleRefusal("the bundle is not a zip: %v", err)
	}
	if err := checkPaths(z); err != nil {
		return app.BlockBundle{}, err
	}
	manifest, err := fs.ReadFile(z, app.ManifestFile)
	if err != nil {
		return app.BlockBundle{}, bundleRefusal("the bundle has no %s at its top", app.ManifestFile)
	}
	m, problems := app.ParseManifest(manifest)
	if len(problems) == 0 {
		problems = app.ValidateManifest(&m, z)
	}
	if len(problems) > 0 {
		return app.BlockBundle{}, bundleRefusal("%s: %s", problems[0].Path, problems[0].Message)
	}
	if m.Contract != app.ContractBlocks || len(m.Provides.Blocks) == 0 || len(m.Provides.Stages) > 0 {
		return app.BlockBundle{}, bundleRefusal("a block app uses contract %d and provides blocks only", app.ContractBlocks)
	}
	if err := checkEntries(z, m.Provides.Blocks); err != nil {
		return app.BlockBundle{}, err
	}
	sum := sha256.Sum256(raw)
	return app.BlockBundle{App: m.App, Version: m.Version, SHA256: hex.EncodeToString(sum[:]), Family: family, Blocks: m.Provides.Blocks}, nil
}

func bundleRefusal(format string, a ...any) error {
	return &dataset.FieldError{Field: "bundle", Reason: fmt.Sprintf(format, a...)}
}

func checkPaths(z *zip.Reader) error {
	for _, f := range z.File {
		if !fs.ValidPath(strings.TrimSuffix(f.Name, "/")) || strings.Contains(f.Name, `\`) {
			return bundleRefusal("the bundle has a path outside its folder: %s", f.Name)
		}
	}
	return nil
}

// checkEntries keeps each block's entry under 256 KB and requires it to define run(rows, ctx).
func checkEntries(z *zip.Reader, blocks []app.BlockApp) error {
	for _, b := range blocks {
		if b.Runtime == app.RuntimeSageMaker || b.Runtime == app.RuntimeSageMakerEndpoint {
			continue
		}
		entry, err := z.Open(path.Clean(b.Entry))
		if err != nil {
			return bundleRefusal("the bundle has no entry %s", b.Entry)
		}
		code, err := io.ReadAll(io.LimitReader(entry, maxEntryBytes+1))
		_ = entry.Close()
		if err != nil || len(code) > maxEntryBytes {
			return bundleRefusal("the entry %s is over 256 KB", b.Entry)
		}
		if !runDef.Match(code) {
			return bundleRefusal("the entry %s defines no run(rows, ctx)", b.Entry)
		}
	}
	return nil
}
