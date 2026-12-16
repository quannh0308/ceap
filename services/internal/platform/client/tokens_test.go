package client

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

func TestSaveAndLoadTokens(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "ceap")
	want := Tokens{IDToken: "id", RefreshToken: "refresh", ExpiresAt: time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)}
	if err := SaveTokens(dir, "dev", want); err != nil {
		t.Fatal(err)
	}
	got, err := LoadTokens(dir, "dev")
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("tokens mismatch (-want +got):\n%s", diff)
	}
}

func TestSaveTokensFileModes(t *testing.T) {
	tests := []struct {
		name     string
		existing os.FileMode
	}{
		{"new file", 0},
		{"existing world-readable file", 0o644},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "dev.json")
			writeExisting(t, path, tt.existing)
			if err := SaveTokens(dir, "dev", Tokens{IDToken: "id"}); err != nil {
				t.Fatal(err)
			}
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().Perm() != 0o600 {
				t.Fatalf("mode = %v, want 0600", info.Mode().Perm())
			}
		})
	}
}

func writeExisting(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if mode == 0 {
		return
	}
	if err := os.WriteFile(path, []byte("{}"), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func TestSavedTokenFileHoldsOnlyTokens(t *testing.T) {
	dir := t.TempDir()
	if err := SaveTokens(dir, "dev", Tokens{IDToken: "id", RefreshToken: "r"}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "dev.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.ToLower(string(data)), "password") {
		t.Fatalf("token file mentions a password: %s", data)
	}
}

func TestLoadTokensMissingFile(t *testing.T) {
	_, err := LoadTokens(t.TempDir(), "dev")
	if !errors.Is(err, ErrNoTokens) {
		t.Fatalf("err = %v, want ErrNoTokens", err)
	}
	if !strings.Contains(err.Error(), "ceap login --stage dev") {
		t.Fatalf("err = %v, want a hint to run ceap login", err)
	}
}

func TestLoadTokensBadFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "dev.json"), []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadTokens(dir, "dev"); err == nil {
		t.Fatal("want an error for a corrupt file")
	}
}

func TestSaveTokensUnwritableDir(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SaveTokens(filepath.Join(file, "ceap"), "dev", Tokens{}); err == nil {
		t.Fatal("want an error when the directory cannot be created")
	}
}

func TestLoadTokensUnreadable(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "dev.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadTokens(dir, "dev"); err == nil || errors.Is(err, ErrNoTokens) {
		t.Fatalf("err = %v, want a read error", err)
	}
}
