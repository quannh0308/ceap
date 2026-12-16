package program

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadDirReadsTheSpecAndItsGapFile(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(SpecFile, catalogFillYAML)
	write("gaps.sql", validGapsSQL)
	spec, sql, err := LoadDir(dir)
	if err != nil || string(spec) != catalogFillYAML || string(sql) != validGapsSQL {
		t.Fatalf("spec %q, sql %q, err %v", spec, sql, err)
	}
	write(SpecFile, "gaps: [\n")
	if spec, sql, err := LoadDir(dir); err != nil || len(spec) == 0 || sql != nil {
		t.Fatalf("spec %q, sql %q, err %v", spec, sql, err)
	}
	write(SpecFile, "gaps: other.sql\n")
	if _, _, err := LoadDir(dir); err == nil {
		t.Fatal("a missing gap file loaded")
	}
}
