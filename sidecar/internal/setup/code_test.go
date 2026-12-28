package setup

import (
	"bytes"
	"compress/flate"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
)

func TestSetupCodeRoundTrip(t *testing.T) {
	for _, b := range []Bundle{
		{Text: "# 给小明\nOPENAI_API_KEY=sk-test-123\n"},
		{Subscribe: "https://example.com/plugins.json"},
		{Subscribe: "https://example.com/plugins.json", Import: "https://example.com/a.env", Text: "MODEL=x"},
	} {
		code, err := SealCode(b)
		if err != nil {
			t.Fatal(err)
		}
		if !IsCode(code) || strings.Contains(code, "sk-test") || strings.Contains(code, "example") {
			t.Fatalf("code: %s", code)
		}
		got, err := OpenCode(" " + code + "\n")
		if err != nil || got != b {
			t.Fatalf("got %+v, %v", got, err)
		}
		if again, _ := SealCode(b); again == code {
			t.Fatal("two codes of one bundle are the same")
		}
	}
}

func TestSetupCodeRefusesDamage(t *testing.T) {
	code, err := SealCode(Bundle{Text: "OPENAI_API_KEY=sk-test-123"})
	if err != nil {
		t.Fatal(err)
	}
	mid := len(code) / 2
	flip := byte('A')
	if code[mid] == 'A' {
		flip = 'B'
	}
	for _, bad := range []string{"", "OTC1_", "OTC1_AAAA", code[:len(code)-3], code[:mid] + string(flip) + code[mid+1:],
		code + "。", "OTC2_" + code[5:], CodePrefix + strings.Repeat("A", maxCodeChars)} {
		if _, err := OpenCode(bad); err == nil {
			t.Fatalf("accepted %.40q", bad)
		}
	}
	if _, err := SealCode(Bundle{Text: " \n"}); err == nil {
		t.Fatal("sealed nothing")
	}
}

func TestSetupCodeRefusesBadURL(t *testing.T) {
	badURLs := []string{
		"not-a-url",
		"javascript:alert(1)",
		"file:///etc/passwd",
		"https://user:pass@example.com/plugins.json",
		"https:///no-host",
	}
	for _, u := range badURLs {
		if _, err := SealCode(Bundle{Subscribe: u}); err == nil {
			t.Fatalf("SealCode accepted bad subscribe %q", u)
		}
		if _, err := SealCode(Bundle{Import: u}); err == nil {
			t.Fatalf("SealCode accepted bad import %q", u)
		}
	}
	// Even a validly encrypted payload with a crafted bad URL must be rejected by OpenCode.
	raw, err := json.Marshal(Bundle{Subscribe: "javascript:alert(1)"})
	if err != nil {
		t.Fatal(err)
	}
	var packed bytes.Buffer
	w, _ := flate.NewWriter(&packed, flate.BestCompression)
	_, _ = w.Write(raw)
	_ = w.Close()
	aead, _ := codeAEAD()
	nonce := make([]byte, aead.NonceSize())
	crafted := CodePrefix + base64.RawURLEncoding.EncodeToString(aead.Seal(nonce, nonce, packed.Bytes(), []byte(CodePrefix)))
	if _, err := OpenCode(crafted); err == nil {
		t.Fatal("OpenCode accepted crafted javascript: URL")
	}
}
