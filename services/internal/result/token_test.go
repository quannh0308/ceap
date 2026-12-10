package result

import (
	"errors"
	"testing"
	"time"

	"pgregory.net/rapid"
)

var (
	testKey  = []byte("0123456789abcdef0123456789abcdef")
	issuedAt = time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
)

func TestVerifyTokenReadsTheClaims(t *testing.T) {
	token := SignToken(testKey, "01JF3Q8M6Y4K2T9W0B5N7C1D2E", "a1", issuedAt.Add(TokenTTL))
	c, err := VerifyToken(testKey, token, issuedAt.Add(13*24*time.Hour))
	if err != nil || c.RunID != "01JF3Q8M6Y4K2T9W0B5N7C1D2E" || c.ActionID != "a1" || c.KeyID != KeyID || !c.Expires.Equal(issuedAt.Add(TokenTTL)) {
		t.Fatalf("claims %+v, err %v", c, err)
	}
}

func TestVerifyTokenErrors(t *testing.T) {
	good := SignToken(testKey, "r", "a", issuedAt.Add(TokenTTL))
	forged := func(payload string) string {
		return encoding.EncodeToString([]byte(payload)) + "." + signClaims(testKey, encoding.EncodeToString([]byte(payload)))
	}
	cases := []struct {
		name, token string
		at          time.Time
		want        error
	}{
		{"expired", good, issuedAt.Add(TokenTTL), ErrTokenExpired},
		{"other key", SignToken([]byte("other"), "r", "a", issuedAt.Add(TokenTTL)), issuedAt, ErrInvalidToken},
		{"no dot", "abc", issuedAt, ErrInvalidToken},
		{"bad base64", "!!!." + signClaims(testKey, "!!!"), issuedAt, ErrInvalidToken},
		{"three parts", forged("r|a|1"), issuedAt, ErrInvalidToken},
		{"empty action", forged("r||1|1"), issuedAt, ErrInvalidToken},
		{"bad expiry", forged("r|a|soon|1"), issuedAt, ErrInvalidToken},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := VerifyToken(testKey, c.token, c.at); !errors.Is(err, c.want) {
				t.Fatalf("err = %v, want %v", err, c.want)
			}
		})
	}
}

func TestTokenWithOneByteChangedFails(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		run := rapid.StringMatching(`[0-9A-Z]{26}`).Draw(t, "run")
		action := rapid.StringMatching(`[0-9a-f]{26}`).Draw(t, "action")
		token := []byte(SignToken(testKey, run, action, issuedAt.Add(TokenTTL)))
		i := rapid.IntRange(0, len(token)-1).Draw(t, "index")
		b := rapid.Byte().Filter(func(b byte) bool { return b != token[i] }).Draw(t, "byte")
		token[i] = b
		if _, err := VerifyToken(testKey, string(token), issuedAt); err == nil {
			t.Fatalf("a token with byte %d changed was accepted", i)
		}
	})
}
