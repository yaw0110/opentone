package plugin

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/md5"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"math/big"
	"strings"

	"github.com/dop251/goja"
)

// Encodings: utf8 (default text), binary (one char per byte), hex, base64 (std or url-safe, padding optional).

func decodeIn(s, enc string) ([]byte, error) {
	switch enc {
	case "", "utf8":
		return []byte(s), nil
	case "binary":
		out := make([]byte, 0, len(s))
		for _, r := range s {
			if r > 255 {
				return nil, errors.New("binary 字符串里有大于 255 的字符")
			}
			out = append(out, byte(r))
		}
		return out, nil
	case "hex":
		return hex.DecodeString(strings.TrimSpace(s))
	case "base64":
		s = strings.TrimSpace(s)
		for _, e := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
			if b, err := e.DecodeString(s); err == nil {
				return b, nil
			}
		}
		return nil, errors.New("不是合格的 base64")
	}
	return nil, fmt.Errorf("编码 %q 不认识（utf8 / binary / hex / base64）", enc)
}

func encodeOut(b []byte, enc string) (string, error) {
	switch enc {
	case "", "hex":
		return hex.EncodeToString(b), nil
	case "base64":
		return base64.StdEncoding.EncodeToString(b), nil
	case "binary":
		var sb strings.Builder
		for _, c := range b {
			sb.WriteRune(rune(c))
		}
		return sb.String(), nil
	case "utf8":
		return strings.ToValidUTF8(string(b), "�"), nil
	}
	return "", fmt.Errorf("编码 %q 不认识（hex / base64 / binary / utf8）", enc)
}

func optStr(c goja.FunctionCall, i int) string {
	a := c.Argument(i)
	if goja.IsUndefined(a) || goja.IsNull(a) {
		return ""
	}
	return a.String()
}

func (v *vm) must(s string, err error) goja.Value {
	if err != nil {
		v.throw("%v", err)
	}
	return v.rt.ToValue(s)
}

func (v *vm) bytesArg(c goja.FunctionCall, i int, enc string) []byte {
	b, err := decodeIn(c.Argument(i).String(), enc)
	if err != nil {
		v.throw("%v", err)
	}
	return b
}

func (v *vm) cryptoObject() *goja.Object {
	o := v.rt.NewObject()
	digest := func(newH func() hash.Hash) func(goja.FunctionCall) goja.Value {
		return func(c goja.FunctionCall) goja.Value {
			h := newH()
			h.Write(v.bytesArg(c, 0, optStr(c, 2)))
			return v.must(encodeOut(h.Sum(nil), optStr(c, 1)))
		}
	}
	_ = o.Set("md5", digest(md5.New))
	_ = o.Set("sha1", digest(sha1.New))
	_ = o.Set("sha256", digest(sha256.New))
	_ = o.Set("hmacSha256", func(c goja.FunctionCall) goja.Value {
		in := optStr(c, 3)
		m := hmac.New(sha256.New, v.bytesArg(c, 0, in))
		m.Write(v.bytesArg(c, 1, in))
		return v.must(encodeOut(m.Sum(nil), optStr(c, 2)))
	})
	_ = o.Set("randomBytes", func(c goja.FunctionCall) goja.Value {
		n := c.Argument(0).ToInteger()
		if n < 1 || n > 1024 {
			v.throw("randomBytes：n 必须在 1～1024")
		}
		b := make([]byte, n)
		_, _ = rand.Read(b)
		return v.must(encodeOut(b, optStr(c, 1)))
	})
	_ = o.Set("aesEncrypt", func(c goja.FunctionCall) goja.Value { return v.aes(c, true) })
	_ = o.Set("aesDecrypt", func(c goja.FunctionCall) goja.Value { return v.aes(c, false) })
	_ = o.Set("rsaEncrypt", v.rsaEncrypt)
	return o
}

type aesOpts struct {
	Mode    string `json:"mode"`
	Key     string `json:"key"`
	IV      string `json:"iv"`
	Data    string `json:"data"`
	Padding string `json:"padding"`
	In      string `json:"in"`
	Out     string `json:"out"`
	KeyIn   string `json:"keyIn"`
}

func (v *vm) opts(c goja.FunctionCall, dst any) {
	s, err := v.stringify(c.Argument(0))
	if err != nil || json.Unmarshal([]byte(s), dst) != nil {
		v.throw("参数必须是对象")
	}
}

func (v *vm) aes(c goja.FunctionCall, enc bool) goja.Value {
	var o aesOpts
	v.opts(c, &o)
	key, err := decodeIn(o.Key, o.KeyIn)
	if err != nil {
		v.throw("aes key：%v", err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		v.throw("aes key 长度必须是 16 / 24 / 32 字节")
	}
	inEnc, outEnc := o.In, o.Out
	if enc && outEnc == "" {
		outEnc = "base64"
	}
	if !enc {
		if inEnc == "" {
			inEnc = "base64"
		}
		if outEnc == "" {
			outEnc = "utf8"
		}
	}
	data, err := decodeIn(o.Data, inEnc)
	if err != nil {
		v.throw("aes data：%v", err)
	}
	pad := o.Padding
	if pad == "" {
		pad = "pkcs7"
	}
	if pad != "pkcs7" && pad != "none" {
		v.throw("aes padding 只能是 pkcs7 或 none")
	}
	bs := block.BlockSize()
	if enc && pad == "pkcs7" {
		n := bs - len(data)%bs
		data = append(data, bytesRepeat(byte(n), n)...)
	}
	if len(data)%bs != 0 {
		v.throw("aes 数据长度不是 16 的倍数")
	}
	out := make([]byte, len(data))
	switch o.Mode {
	case "", "cbc":
		iv, err := decodeIn(o.IV, o.KeyIn)
		if err != nil || len(iv) != bs {
			v.throw("aes cbc 的 iv 必须是 16 字节")
		}
		if enc {
			cipher.NewCBCEncrypter(block, iv).CryptBlocks(out, data)
		} else {
			cipher.NewCBCDecrypter(block, iv).CryptBlocks(out, data)
		}
	case "ecb":
		for i := 0; i < len(data); i += bs {
			if enc {
				block.Encrypt(out[i:i+bs], data[i:i+bs])
			} else {
				block.Decrypt(out[i:i+bs], data[i:i+bs])
			}
		}
	default:
		v.throw("aes mode 只能是 cbc 或 ecb")
	}
	if !enc && pad == "pkcs7" {
		if len(out) == 0 {
			v.throw("aes 解密结果为空")
		}
		n := int(out[len(out)-1])
		if n == 0 || n > bs || n > len(out) {
			v.throw("aes 解密后的填充不对（密钥或数据错了？）")
		}
		out = out[:len(out)-n]
	}
	return v.must(encodeOut(out, outEnc))
}

func bytesRepeat(b byte, n int) []byte {
	out := make([]byte, n)
	for i := range out {
		out[i] = b
	}
	return out
}

type rsaOpts struct {
	Modulus  string `json:"modulus"`
	Exponent string `json:"exponent"`
	Data     string `json:"data"`
	Padding  string `json:"padding"`
	In       string `json:"in"`
	Out      string `json:"out"`
}

// rsaEncrypt: padding "none" is textbook RSA (m^e mod n, left-padded to the modulus size),
// which several web players use; "pkcs1" is PKCS #1 v1.5.
func (v *vm) rsaEncrypt(c goja.FunctionCall) goja.Value {
	var o rsaOpts
	v.opts(c, &o)
	n, ok := new(big.Int).SetString(strings.TrimPrefix(o.Modulus, "0x"), 16)
	if !ok || n.BitLen() < 256 || n.BitLen() > 8192 {
		v.throw("rsa modulus 必须是 256～8192 位的十六进制数")
	}
	e, ok := new(big.Int).SetString(strings.TrimPrefix(o.Exponent, "0x"), 16)
	if !ok || !e.IsInt64() || e.Int64() < 3 {
		v.throw("rsa exponent 必须是十六进制数")
	}
	data, err := decodeIn(o.Data, o.In)
	if err != nil {
		v.throw("rsa data：%v", err)
	}
	size := (n.BitLen() + 7) / 8
	var out []byte
	switch o.Padding {
	case "", "none":
		m := new(big.Int).SetBytes(data)
		if m.Cmp(n) >= 0 {
			v.throw("rsa 数据比模数大")
		}
		r := new(big.Int).Exp(m, e, n).Bytes()
		out = make([]byte, size)
		copy(out[size-len(r):], r)
	case "pkcs1":
		pub := &rsa.PublicKey{N: n, E: int(e.Int64())}
		out, err = rsa.EncryptPKCS1v15(rand.Reader, pub, data)
		if err != nil {
			v.throw("rsa：%v", err)
		}
	default:
		v.throw("rsa padding 只能是 none 或 pkcs1")
	}
	return v.must(encodeOut(out, o.Out))
}

func (v *vm) encodeObject() *goja.Object {
	o := v.rt.NewObject()
	_ = o.Set("base64", func(c goja.FunctionCall) goja.Value {
		return v.must(encodeOut(v.bytesArg(c, 0, optStr(c, 1)), "base64"))
	})
	_ = o.Set("unbase64", func(c goja.FunctionCall) goja.Value {
		out := optStr(c, 1)
		if out == "" {
			out = "utf8"
		}
		return v.must(encodeOut(v.bytesArg(c, 0, "base64"), out))
	})
	_ = o.Set("hex", func(c goja.FunctionCall) goja.Value {
		return v.must(encodeOut(v.bytesArg(c, 0, optStr(c, 1)), "hex"))
	})
	_ = o.Set("unhex", func(c goja.FunctionCall) goja.Value {
		out := optStr(c, 1)
		if out == "" {
			out = "utf8"
		}
		return v.must(encodeOut(v.bytesArg(c, 0, "hex"), out))
	})
	return o
}
