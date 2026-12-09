package client

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

var ErrNoTokens = errors.New("no saved tokens")

type Tokens struct {
	IDToken      string    `json:"idToken"`
	RefreshToken string    `json:"refreshToken"`
	ExpiresAt    time.Time `json:"expiresAt"`
}

func tokenPath(dir, stage string) string {
	return filepath.Join(dir, stage+".json")
}

func SaveTokens(dir, stage string, t Tokens) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("save tokens for %s: %w", stage, err)
	}
	data, err := json.Marshal(t)
	if err != nil {
		return fmt.Errorf("save tokens for %s: %w", stage, err)
	}
	path := tokenPath(dir, stage)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return fmt.Errorf("save tokens for %s: %w", stage, err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		return fmt.Errorf("save tokens for %s: %w", stage, err)
	}
	return nil
}

func LoadTokens(dir, stage string) (Tokens, error) {
	data, err := os.ReadFile(tokenPath(dir, stage))
	if errors.Is(err, fs.ErrNotExist) {
		return Tokens{}, fmt.Errorf("%w for stage %s: run ceap login --stage %s", ErrNoTokens, stage, stage)
	}
	if err != nil {
		return Tokens{}, fmt.Errorf("load tokens for %s: %w", stage, err)
	}
	var t Tokens
	if err := json.Unmarshal(data, &t); err != nil {
		return Tokens{}, fmt.Errorf("load tokens for %s: %w", stage, err)
	}
	return t, nil
}
