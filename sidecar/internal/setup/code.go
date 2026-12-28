package setup

import (
	"bytes"
	"compress/flate"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/url"
	"regexp"
	"strings"
)

// A setup code (docs/wiki/platform/open-link.md) is a whole setup in one string: a subscription, the
// address of a setup file, the text of one, or any of them together. It is compressed, then sealed with
// AES-256-GCM, so it reads as noise wherever it is passed on, and a damaged copy is refused whole.
//
// The key is in this file, and this file is public: whoever takes the trouble can open a code. That is
// the trade for a code that works on a fresh install with nothing to type. It keeps a key from being
// read off a chat window; it does not keep it from the person the code was given to.

// CodePrefix starts every code; the digit is the format's version.
const CodePrefix = "OTC1_"

const (
	maxCodeChars  = 64 << 10
	maxCodeBundle = 1 << 20 // unpacked
	maxCodeURL    = 4096
)

var codeKey = sha256.Sum256([]byte("OpenTone setup code v1"))

var codeShape = regexp.MustCompile(`^OTC1_[A-Za-z0-9_-]+$`)

// Bundle is what a code holds.
type Bundle struct {
	Subscribe string `json:"s,omitempty"` // address of a plugins.json to subscribe to
	Import    string `json:"i,omitempty"` // address of a setup file
	Text      string `json:"t,omitempty"` // the text of a setup file; may hold keys: never logged or returned
}

func (b Bundle) empty() bool {
	return b.Subscribe == "" && b.Import == "" && strings.TrimSpace(b.Text) == ""
}

func validCodeURL(raw string) bool {
	if raw == "" {
		return true
	}
	if len(raw) > maxCodeURL || strings.TrimSpace(raw) != raw {
		return false
	}
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Hostname() != "" && u.User == nil
}

// IsCode reports whether s, as a whole, has the shape of a code.
func IsCode(s string) bool { return codeShape.MatchString(strings.TrimSpace(s)) }

func codeAEAD() (cipher.AEAD, error) {
	block, err := aes.NewCipher(codeKey[:])
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// SealCode makes the code of a bundle. Two codes of the same bundle differ.
func SealCode(b Bundle) (string, error) {
	if b.empty() {
		return "", badf("没有要分享的内容")
	}
	if !validCodeURL(b.Subscribe) || !validCodeURL(b.Import) {
		return "", badf("配置码里的地址格式不对")
	}
	plain, err := json.Marshal(b)
	if err != nil {
		return "", err
	}
	if len(plain) > maxCodeBundle {
		return "", badf("配置太长，放不进配置码")
	}
	var packed bytes.Buffer
	w, err := flate.NewWriter(&packed, flate.BestCompression)
	if err != nil {
		return "", err
	}
	if _, err := w.Write(plain); err != nil {
		return "", err
	}
	if err := w.Close(); err != nil {
		return "", err
	}
	aead, err := codeAEAD()
	if err != nil {
		return "", err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	code := CodePrefix + base64.RawURLEncoding.EncodeToString(aead.Seal(nonce, nonce, packed.Bytes(), []byte(CodePrefix)))
	if len(code) > maxCodeChars {
		return "", badf("配置太长，放不进配置码")
	}
	return code, nil
}

// OpenCode reads a code back.
func OpenCode(code string) (Bundle, error) {
	broken := badf("这段配置码不完整或已损坏，请让对方重新发一次，完整复制")
	code = strings.TrimSpace(code)
	if len(code) > maxCodeChars || !IsCode(code) {
		return Bundle{}, broken
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(code, CodePrefix))
	if err != nil {
		return Bundle{}, broken
	}
	aead, err := codeAEAD()
	if err != nil {
		return Bundle{}, err
	}
	if len(raw) < aead.NonceSize() {
		return Bundle{}, broken
	}
	packed, err := aead.Open(nil, raw[:aead.NonceSize()], raw[aead.NonceSize():], []byte(CodePrefix))
	if err != nil {
		return Bundle{}, broken
	}
	plain, err := io.ReadAll(io.LimitReader(flate.NewReader(bytes.NewReader(packed)), maxCodeBundle+1))
	if err != nil || len(plain) > maxCodeBundle {
		return Bundle{}, broken
	}
	var b Bundle
	if json.Unmarshal(plain, &b) != nil || b.empty() || !validCodeURL(b.Subscribe) || !validCodeURL(b.Import) {
		return Bundle{}, broken
	}
	return b, nil
}
