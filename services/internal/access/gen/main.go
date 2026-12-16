// Command gen writes the access table and the guard from the x-ceap declarations of api/openapi.yaml.
package main

import (
	"fmt"
	"os"
	"path/filepath"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: gen <openapi.yaml> <output dir>")
		os.Exit(2)
	}
	if err := generate(os.Args[1], os.Args[2]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func generate(specPath, outDir string) error {
	spec, err := os.ReadFile(specPath)
	if err != nil {
		return fmt.Errorf("read spec: %w", err)
	}
	ops, err := LoadOperations(spec)
	if err != nil {
		return err
	}
	table, guard, err := Render(ops)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(outDir, "table_gen.go"), table, 0o600); err != nil {
		return fmt.Errorf("write table: %w", err)
	}
	if err := os.WriteFile(filepath.Join(outDir, "guard_gen.go"), guard, 0o600); err != nil {
		return fmt.Errorf("write guard: %w", err)
	}
	return nil
}
