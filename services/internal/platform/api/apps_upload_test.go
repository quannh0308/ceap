package api

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/app"
)

type bundleObjects struct{ puts map[string][]byte }

func (m *bundleObjects) PutObject(_ context.Context, key string, body []byte) error {
	m.puts[key] = body
	return nil
}

func (m *bundleObjects) GetObject(_ context.Context, key string) ([]byte, error) {
	if b, ok := m.puts[key]; ok {
		return b, nil
	}
	return nil, errors.New("no such key")
}

const selectManifest = `app: top-select
version: 1.0.0
publisher: owner
summary: Picks the highest scores first.
contract: 2
provides:
  blocks:
    - block: %s
      purposes: [classify, rank]
      runtime: glue
      entry: %s/job.py
      cost: {rowsPerWorkerSecond: 50000}
`

func zipOf(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for name, body := range files {
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.Write([]byte(body))
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func selectBundle(t *testing.T, block string) []byte {
	t.Helper()
	manifest := strings.ReplaceAll(selectManifest, "%s", block)
	return zipOf(t, map[string]string{"app.yaml": manifest, block + "/job.py": "def run(rows, ctx):\n    return rows[:10]\n"})
}

func refusedBundle(t *testing.T, raw []byte, want string) {
	t.Helper()
	_, err := CheckBundle("shop_orders", raw)
	var fe *dataset.FieldError
	if !errors.As(err, &fe) || !strings.Contains(fe.Reason, want) {
		t.Fatalf("want a refusal with %q, got %v", want, err)
	}
}

func TestAnUploadedBundleIsStoredByItsHashUnderBlockApps(t *testing.T) {
	g := newRecipeRig()
	objects := &bundleObjects{puts: map[string][]byte{}}
	g.s.deps.PinObjects = objects
	raw := selectBundle(t, "select")
	out, err := g.s.UploadFamilyApp(context.Background(), gen.UploadFamilyAppRequestObject{Id: "shop_orders", Body: bytes.NewReader(raw)})
	up, ok := out.(gen.UploadFamilyApp200JSONResponse)
	sum := sha256.Sum256(raw)
	if err != nil || !ok || up.Sha256 != hex.EncodeToString(sum[:]) || up.App != "top-select" || (*up.Blocks)[0] != "select" {
		t.Fatalf("%+v %v", out, err)
	}
	for key := range objects.puts {
		if !strings.HasPrefix(key, app.BlockAppsPrefix+"/top-select/"+up.Sha256+"/") {
			t.Errorf("the upload wrote outside its bundle folder: %s", key)
		}
	}
	if !bytes.Equal(objects.puts[app.BundleKey("top-select", up.Sha256)], raw) || !strings.Contains(string(objects.puts[app.BundleFamilyKey("top-select", up.Sha256, "shop_orders")]), `"family":"shop_orders"`) {
		t.Fatal("the bundle or its record is not stored")
	}
}

func TestAnEntryWithTypeHintsPassesTheUploadCheck(t *testing.T) {
	code := "from typing import Any\n\ndef run(rows: list[dict[str, Any]], ctx: dict[str, Any]) -> dict[str, Any]:\n    return {}\n"
	raw := zipOf(t, map[string]string{"app.yaml": strings.ReplaceAll(selectManifest, "%s", "select"), "select/job.py": code})
	if _, err := CheckBundle("shop_orders", raw); err != nil {
		t.Fatal(err)
	}
}

func TestTheUploadCheckRefusesBadBundles(t *testing.T) {
	refusedBundle(t, bytes.Repeat([]byte("x"), maxBundleBytes+1), "over 4 MB")
	refusedBundle(t, []byte("not a zip"), "not a zip")
	refusedBundle(t, selectBundle(t, "train"), "provides.blocks[0].block")
	refusedBundle(t, selectBundle(t, "judge"), "provides.blocks[0].block")
	good := selectBundle(t, "select")
	z, _ := zip.NewReader(bytes.NewReader(good), int64(len(good)))
	files := map[string]string{"../escape.py": "x"}
	for _, f := range z.File {
		r, _ := f.Open()
		var b bytes.Buffer
		_, _ = b.ReadFrom(r)
		files[f.Name] = b.String()
	}
	refusedBundle(t, zipOf(t, files), "outside its folder")
	refusedBundle(t, zipOf(t, map[string]string{"app.yaml": strings.ReplaceAll(selectManifest, "%s", "select"), "select/job.py": "def score(x):\n    pass\n"}), "defines no run(rows, ctx)")
	hosts := strings.ReplaceAll(selectManifest, "%s", "select") + "permissions:\n  - network: [example.com]\n"
	refusedBundle(t, zipOf(t, map[string]string{"app.yaml": hosts, "select/job.py": "def run(rows: list, ctx: dict) -> list:\n    return rows\n"}), "no internet")
}

func TestTheSameBundleUploadedToTwoFamiliesKeepsTwoRecords(t *testing.T) {
	g := newRecipeRig()
	objects := &bundleObjects{puts: map[string][]byte{}}
	g.s.deps.PinObjects = objects
	raw := selectBundle(t, "select")
	for _, family := range []string{"shop_orders", "shop_returns"} {
		if _, err := g.s.UploadFamilyApp(context.Background(), gen.UploadFamilyAppRequestObject{Id: family, Body: bytes.NewReader(raw)}); err != nil {
			t.Fatal(err)
		}
	}
	sum := sha256.Sum256(raw)
	sha := hex.EncodeToString(sum[:])
	for _, family := range []string{"shop_orders", "shop_returns"} {
		b, err := app.ReadBundleRecord(context.Background(), objects.GetObject, "top-select", sha, family)
		if err != nil || b.Family != family {
			t.Fatalf("%s: %+v %v", family, b, err)
		}
	}
	if _, ok := objects.puts[app.BundleRecordKey("top-select", sha)]; ok {
		t.Fatal("the upload still writes the shared record")
	}
}
