package rtsync

import (
	"familyplanner/internal/i18n"

	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
)

// Code — всё, что нужно для подключения, одной строкой:
//
//	https://host:8443/#v=1&pin=…&token=…&key=…
//
// Всё секретное — во фрагменте после «#»: если строку случайно открыть в браузере,
// фрагмент на сервер не уходит. pin — отпечаток ключа TLS сервера (SHA-256 SPKI),
// token — допуск к серверу, key — ключ семьи (шифрование; без него код — «серверный»,
// из него создают семью). Код с ключом — как пароль: передавайте только своим.
type Code struct {
	URL   string // https://host:port (без «/» в конце)
	Pin   string // base64url SHA-256 SPKI; пусто — проверка по системным сертификатам
	Token string
	Key   []byte // 32 байта; nil — код сервера без семьи
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// String — код в каноническом виде.
func (c Code) String() string {
	q := url.Values{}
	q.Set("v", "1")
	if c.Pin != "" {
		q.Set("pin", c.Pin)
	}
	if c.Token != "" {
		q.Set("token", c.Token)
	}
	if c.Key != nil {
		q.Set("key", b64(c.Key))
	}
	// Порядок параметров фиксированный — код одинаков на всех устройствах.
	var parts []string
	for _, k := range []string{"v", "pin", "token", "key"} {
		if v := q.Get(k); v != "" {
			parts = append(parts, k+"="+url.QueryEscape(v))
		}
	}
	return c.URL + "/#" + strings.Join(parts, "&")
}

// Errors — ключи перевода (i18n.T в интерфейсе).
var (
	ErrCodeFormat = errors.New(i18n.N("The connection code is not recognized"))
	ErrCodeHTTPS  = errors.New(i18n.N("The server address must start with https://"))
	ErrCodeKey    = errors.New(i18n.N("The family key in the code is damaged"))
)

// ParseCode разбирает код (лишние пробелы и переносы строк, вставленные мессенджером, убираются).
func ParseCode(s string) (Code, error) {
	s = strings.Join(strings.Fields(s), "")
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return Code{}, ErrCodeFormat
	}
	if u.Scheme != "https" {
		return Code{}, ErrCodeHTTPS
	}
	q, err := url.ParseQuery(u.Fragment)
	if err != nil || q.Get("v") != "1" {
		return Code{}, ErrCodeFormat
	}
	c := Code{URL: "https://" + u.Host + strings.TrimRight(u.Path, "/"), Pin: q.Get("pin"), Token: q.Get("token")}
	if c.Pin != "" {
		if p, err := base64.RawURLEncoding.DecodeString(c.Pin); err != nil || len(p) != sha256.Size {
			return Code{}, ErrCodeFormat
		}
	}
	if k := q.Get("key"); k != "" {
		key, err := base64.RawURLEncoding.DecodeString(k)
		if err != nil || len(key) != 32 {
			return Code{}, ErrCodeKey
		}
		c.Key = key
	}
	return c, nil
}

// WithNewFamily — код с новым случайным ключом семьи.
func (c Code) WithNewFamily() Code {
	c.Key = make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, c.Key); err != nil {
		panic(err) // crypto/rand не отказывает на поддерживаемых платформах
	}
	return c
}

// ---------------------------------------------------------------- ключи

type keys struct {
	space string // имя пространства на сервере (hex), выводится из ключа
	auth  string // допуск к пространству; сервер хранит только его хэш
	aead  cipher.AEAD
}

func derive(master []byte) (keys, error) {
	if len(master) != 32 {
		return keys{}, ErrCodeKey
	}
	k := func(info string, n int) []byte {
		b, err := hkdf.Key(sha256.New, master, nil, info, n)
		if err != nil {
			panic(err)
		}
		return b
	}
	block, err := aes.NewCipher(k("fp-sync/enc/v1", 32))
	if err != nil {
		return keys{}, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return keys{}, err
	}
	return keys{space: hex.EncodeToString(k("fp-sync/space/v1", 16)), auth: b64(k("fp-sync/auth/v1", 32)), aead: aead}, nil
}

// batch — то, что уходит на сервер одним зашифрованным пакетом.
type batch struct {
	N   string `json:"n"` // устройство
	Ops []Op   `json:"ops"`
}

const sealVersion = 1

func (k keys) seal(b batch) ([]byte, error) {
	plain, err := json.Marshal(b)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, k.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	out := append([]byte{sealVersion}, nonce...)
	return k.aead.Seal(out, nonce, plain, []byte(k.space)), nil
}

func (k keys) open(blob []byte) (batch, error) {
	ns := k.aead.NonceSize()
	if len(blob) < 1+ns+k.aead.Overhead() || blob[0] != sealVersion {
		return batch{}, fmt.Errorf("rtsync: bad packet")
	}
	plain, err := k.aead.Open(nil, blob[1:1+ns], blob[1+ns:], []byte(k.space))
	if err != nil {
		return batch{}, fmt.Errorf("rtsync: packet does not decrypt with this family key")
	}
	var b batch
	if err := json.Unmarshal(plain, &b); err != nil {
		return batch{}, err
	}
	return b, nil
}
