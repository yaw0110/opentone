package setup

import (
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"

	"github.com/pelletier/go-toml/v2"
)

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func b64sha256(s string) string {
	sum := sha256.Sum256([]byte(s))
	return base64.StdEncoding.EncodeToString(sum[:])
}

func b64sha384(s string) string {
	sum := sha512.Sum384([]byte(s))
	return base64.StdEncoding.EncodeToString(sum[:])
}

func b64sha512(s string) string {
	sum := sha512.Sum512([]byte(s))
	return base64.StdEncoding.EncodeToString(sum[:])
}

func tomlUnmarshal(b []byte, v any) error { return toml.Unmarshal(b, v) }

// jsonUnmarshal uses numbers as float64 (the loose JSON reader only needs strings and small numbers).
func jsonUnmarshal(b []byte, v any) error { return json.Unmarshal(b, v) }
