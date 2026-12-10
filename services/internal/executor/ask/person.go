package ask

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

const personKeyLength = 32

func PersonKey(key []byte, address string) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("person|" + strings.ToLower(strings.TrimSpace(address))))
	return hex.EncodeToString(mac.Sum(nil))[:personKeyLength]
}
