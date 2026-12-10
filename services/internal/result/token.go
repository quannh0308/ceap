package result

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const (
	TokenTTL   = 14 * 24 * time.Hour
	KeyID      = "1"
	claimParts = 4
)

var (
	ErrInvalidToken = errors.New("invalid_token")
	ErrTokenExpired = errors.New("token_expired")
	encoding        = base64.RawURLEncoding
)

type Claims struct {
	RunID, ActionID, KeyID string
	Expires                time.Time
}

func signClaims(key []byte, payload string) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(payload))
	return encoding.EncodeToString(mac.Sum(nil))
}

func SignToken(key []byte, runID, actionID string, expires time.Time) string {
	payload := encoding.EncodeToString([]byte(strings.Join([]string{runID, actionID, strconv.FormatInt(expires.Unix(), 10), KeyID}, "|")))
	return payload + "." + signClaims(key, payload)
}

func VerifyToken(key []byte, token string, now time.Time) (Claims, error) {
	payload, sig, ok := strings.Cut(token, ".")
	if !ok || !hmac.Equal([]byte(sig), []byte(signClaims(key, payload))) {
		return Claims{}, ErrInvalidToken
	}
	raw, err := encoding.DecodeString(payload)
	if err != nil {
		return Claims{}, fmt.Errorf("%w: %w", ErrInvalidToken, err)
	}
	parts := strings.Split(string(raw), "|")
	if len(parts) != claimParts || parts[0] == "" || parts[1] == "" {
		return Claims{}, ErrInvalidToken
	}
	expiry, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil {
		return Claims{}, fmt.Errorf("%w: %w", ErrInvalidToken, err)
	}
	c := Claims{RunID: parts[0], ActionID: parts[1], KeyID: parts[3], Expires: time.Unix(expiry, 0).UTC()}
	if !now.Before(c.Expires) {
		return c, ErrTokenExpired
	}
	return c, nil
}
