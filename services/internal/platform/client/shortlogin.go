package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/platform/client/gen"
)

var ErrWrongPair = errors.New("wrong user or password")

// IsShortUser says whether a sign-in name is a dev stage short user rather than an email.
func IsShortUser(name string) bool {
	return name != "" && !strings.Contains(name, "@")
}

type shortTokens struct {
	IDToken      string `json:"idToken"`
	RefreshToken string `json:"refreshToken"`
	ExpiresIn    int32  `json:"expiresIn"`
}

// SignInShort signs in on a dev stage with the short pair and returns the CLI client's tokens.
func SignInShort(ctx context.Context, doer gen.HttpRequestDoer, apiURL, user, password string) (Tokens, error) {
	body, err := json.Marshal(map[string]string{"username": user, "password": password, "client": "cli"})
	if err != nil {
		return Tokens{}, fmt.Errorf("short sign-in: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(apiURL, "/")+"/dev/login", bytes.NewReader(body))
	if err != nil {
		return Tokens{}, fmt.Errorf("short sign-in: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := doer.Do(req)
	if err != nil {
		return Tokens{}, fmt.Errorf("short sign-in: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		return Tokens{}, fmt.Errorf("short sign-in: %w", ErrWrongPair)
	}
	if resp.StatusCode != http.StatusOK {
		return Tokens{}, fmt.Errorf("short sign-in: %w %d", ErrUnexpectedStatus, resp.StatusCode)
	}
	var out shortTokens
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return Tokens{}, fmt.Errorf("short sign-in: %w", err)
	}
	return Tokens{IDToken: out.IDToken, RefreshToken: out.RefreshToken, ExpiresAt: time.Now().Add(time.Duration(out.ExpiresIn) * time.Second).UTC()}, nil
}
