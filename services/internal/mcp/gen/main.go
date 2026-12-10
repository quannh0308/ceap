package main

import (
	"fmt"
	"os"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: gen <openapi.yaml> <tools_gen.go>")
		os.Exit(2)
	}
	if err := generateTools(os.Args[1], os.Args[2]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func generateTools(specPath, outPath string) error {
	spec, err := os.ReadFile(specPath)
	if err != nil {
		return fmt.Errorf("read spec: %w", err)
	}
	ops, err := LoadTaggedOperations(spec)
	if err != nil {
		return err
	}
	if err := CheckOperations(ops); err != nil {
		return fmt.Errorf("check tagged operations: %w", err)
	}
	src, err := RenderTools(ops)
	if err != nil {
		return err
	}
	return os.WriteFile(outPath, src, 0o600)
}
