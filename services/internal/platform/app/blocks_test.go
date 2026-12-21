package app

import (
	"testing"
	"testing/fstest"
)

func buildBlockApp() (Manifest, fstest.MapFS) {
	m := Manifest{
		App: "my-select", Version: "1.0.0", Publisher: "p", Summary: "Picks.", Contract: ContractBlocks,
		Provides: Provides{Blocks: []BlockApp{{Block: "select", Purposes: []string{"classify", "rank"}, Runtime: RuntimeGlue, Entry: "select/job.py", Cost: StageCost{RowsPerWorkerSecond: 50000}}}},
	}
	return m, fstest.MapFS{"select/job.py": {Data: []byte("x = 1\n")}}
}

func TestValidateManifestAcceptsABlockApp(t *testing.T) {
	m, files := buildBlockApp()
	if got := ValidateManifest(&m, files); len(got) != 0 {
		t.Fatalf("problems: %v", got)
	}
	if b, ok := m.FindBlock("select", "rank"); !ok || b.Entry != "select/job.py" {
		t.Fatalf("%v %v", b, ok)
	}
	if _, ok := m.FindBlock("select", "forecast"); ok {
		t.Fatal("the app serves classify and rank only")
	}
}

func TestValidateManifestBlockRules(t *testing.T) {
	cases := []struct {
		name string
		edit func(*Manifest)
		path string
	}{
		{"contract 1", func(m *Manifest) { m.Contract = Contract }, "contract"},
		{"contract 3", func(m *Manifest) { m.Contract = 3 }, "contract"},
		{"filter takes no app", func(m *Manifest) { m.Provides.Blocks[0].Block = "filter" }, "provides.blocks[0].block"},
		{"twice", func(m *Manifest) { m.Provides.Blocks = append(m.Provides.Blocks, m.Provides.Blocks[0]) }, "provides.blocks[1].block"},
		{"no purpose", func(m *Manifest) { m.Provides.Blocks[0].Purposes = nil }, "provides.blocks[0].purposes"},
		{"bad purpose", func(m *Manifest) { m.Provides.Blocks[0].Purposes = []string{"predict"} }, "provides.blocks[0].purposes"},
		{"lambda", func(m *Manifest) { m.Provides.Blocks[0].Runtime = RuntimeLambda }, "provides.blocks[0].runtime"},
		{"entry outside", func(m *Manifest) { m.Provides.Blocks[0].Entry = "score/job.py" }, "provides.blocks[0].entry"},
		{"zero cost", func(m *Manifest) { m.Provides.Blocks[0].Cost.RowsPerWorkerSecond = 0 }, "provides.blocks[0].cost.rowsPerWorkerSecond"},
		{"a host", func(m *Manifest) { m.Permissions = []Permission{{Network: []string{"example.com"}}} }, "permissions"},
		{"also a template", func(m *Manifest) { m.Provides.Templates = []Template{{Name: "sample", Dir: "template"}} }, "provides"},
	}
	for _, tc := range cases {
		m, files := buildBlockApp()
		for k, v := range buildFiles() {
			files[k] = v
		}
		tc.edit(&m)
		found := false
		for _, p := range ValidateManifest(&m, files) {
			found = found || p.Path == tc.path
		}
		if !found {
			t.Errorf("%s: want a problem at %s", tc.name, tc.path)
		}
	}
}
