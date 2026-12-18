package app

import (
	"errors"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/quannh0308/ceap/apps"
)

const sampleManifest = "app: sample-app\nversion: 1.0.0\npublisher: ceap\nsummary: A sample.\ncontract: 1\nprovides:\n  templates:\n    - name: sample\n      dir: template\n"

func buildCatalogFiles() fstest.MapFS {
	return fstest.MapFS{
		"sample-app/app.yaml":              {Data: []byte(sampleManifest)},
		"sample-app/template/program.yaml": {Data: []byte(templateSpec)},
		"sample-app/template/gaps.sql":     {Data: []byte("select 1")},
	}
}

func TestLoadCatalogReadsTheCommittedApps(t *testing.T) {
	c, err := LoadCatalog(apps.Catalog)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, e := range c.Apps() {
		ids = append(ids, e.Manifest.App+":"+e.Manifest.Runtime())
	}
	if strings.Join(ids, ",") != "anomaly-watch:declarative,catalog-fill:declarative,catalog-fill-grounded:declarative,csv-url-connector:lambda,customer-value:declarative,data-fix:declarative,data-insights:declarative,drawings:declarative,features-sql:glue,fraud-check:declarative,fraud-check-features:glue,github-route:lambda,log-connector:lambda,logistic-model:glue,rag-enrich:lambda,review-request:declarative,slack-ask:lambda,slot-probe:glue" {
		t.Fatalf("apps = %v", ids)
	}
	raw, err := fs.ReadFile(c.TemplateFS(), "review-request/templates/email-subject.txt")
	if err != nil || len(raw) == 0 {
		t.Fatalf("read template file: %v", err)
	}
}

func TestTemplateFSReturnsTheAppFiles(t *testing.T) {
	files := buildCatalogFiles()
	c, err := LoadCatalog(files)
	if err != nil {
		t.Fatal(err)
	}
	got, err := fs.ReadFile(c.TemplateFS(), "sample/gaps.sql")
	if err != nil || string(got) != "select 1" {
		t.Fatalf("got %q, %v", got, err)
	}
	for _, name := range []string{"other/gaps.sql", "sample/none.sql", "../x"} {
		if _, err := fs.ReadFile(c.TemplateFS(), name); err == nil {
			t.Fatalf("want an error for %s", name)
		}
	}
	if _, err := fs.ReadFile(c.TemplateFS(), "other/program.yaml"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("want not exist, got %v", err)
	}
}

func TestFindApp(t *testing.T) {
	c, err := LoadCatalog(buildCatalogFiles())
	if err != nil {
		t.Fatal(err)
	}
	if e, err := c.FindApp("sample-app"); err != nil || e.Manifest.Version != "1.0.0" || len(e.Raw) == 0 {
		t.Fatalf("find: %+v %v", e, err)
	}
	if _, err := c.FindApp("none"); !errors.Is(err, ErrUnknownApp) {
		t.Fatalf("want unknown app, got %v", err)
	}
}

func TestLoadCatalogRejectsBadFolders(t *testing.T) {
	cases := map[string]func(fstest.MapFS){
		"invalid manifest": func(f fstest.MapFS) { f["sample-app/app.yaml"] = &fstest.MapFile{Data: []byte("app: sample-app\n")} },
		"unparsable":       func(f fstest.MapFS) { f["sample-app/app.yaml"] = &fstest.MapFile{Data: []byte("app: [\n")} },
		"folder name": func(f fstest.MapFS) {
			f["other-app/app.yaml"] = f["sample-app/app.yaml"]
			f["other-app/template/program.yaml"] = f["sample-app/template/program.yaml"]
			f["other-app/template/gaps.sql"] = f["sample-app/template/gaps.sql"]
		},
		"duplicate template": func(f fstest.MapFS) {
			f["copy-app/app.yaml"] = &fstest.MapFile{Data: []byte(strings.Replace(sampleManifest, "app: sample-app", "app: copy-app", 1))}
			f["copy-app/template/program.yaml"] = f["sample-app/template/program.yaml"]
			f["copy-app/template/gaps.sql"] = f["sample-app/template/gaps.sql"]
		},
	}
	for name, edit := range cases {
		t.Run(name, func(t *testing.T) {
			files := buildCatalogFiles()
			edit(files)
			if _, err := LoadCatalog(files); err == nil {
				t.Fatal("want an error")
			}
		})
	}
}

func TestOpenTemplatesReportsALoadError(t *testing.T) {
	files := buildCatalogFiles()
	files["sample-app/app.yaml"] = &fstest.MapFile{Data: []byte("app: [\n")}
	if _, err := fs.ReadFile(OpenTemplates(files), "sample/gaps.sql"); err == nil {
		t.Fatal("want an error")
	}
	if _, err := fs.ReadFile(OpenTemplates(buildCatalogFiles()), "sample/gaps.sql"); err != nil {
		t.Fatal(err)
	}
}
