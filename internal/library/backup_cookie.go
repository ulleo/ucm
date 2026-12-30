package library

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/json"
	"errors"
	"strings"

	"golang.org/x/crypto/argon2"
)

// Cookie v1 uses fixed parameters. A backup cannot choose how much memory
// or CPU to consume. GCM generates and prefixes a new nonce on every Seal.
type encryptedCookie struct {
	Version int    `json:"version"`
	Salt    []byte `json:"salt"`
	Data    []byte `json:"data"`
}

func cookieCipher(password string, salt []byte) (cipher.AEAD, error) {
	key := argon2.IDKey([]byte(password), salt, 3, 64*1024, 4, 32)
	defer clear(key)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

// Bind the secret to this database and the original portable settings, not
// to the paths the user later edits on the restore screen.
func (b backupSettings) cookieContext(hash string) ([]byte, error) {
	b.Cookie = nil
	return json.Marshal(backupMetadata{Version: 1, DatabaseSHA256: hash, Settings: &b})
}

func (b *backupSettings) encryptCookie(cookie, password, hash string) error {
	context, err := b.cookieContext(hash)
	if err != nil {
		return err
	}
	c := encryptedCookie{Version: 1, Salt: make([]byte, 16)}
	rand.Read(c.Salt)
	aead, err := cookieCipher(password, c.Salt)
	if err != nil {
		return err
	}
	c.Data = aead.Seal(nil, nil, []byte(cookie), context)
	b.Cookie, err = json.Marshal(c)
	return err
}

func (a *backupArchive) decryptCookie(password string) (string, error) {
	failed := errors.New("Cookie 密码不正确或加密数据已损坏。请重试，或跳过 Cookie 恢复。")
	var c encryptedCookie
	if json.Unmarshal(a.settings.Cookie, &c) != nil || c.Version != 1 || len(c.Salt) != 16 || len(c.Data) == 0 {
		return "", failed
	}
	context, err := a.settings.cookieContext(a.digest)
	if err != nil {
		return "", failed
	}
	aead, err := cookieCipher(password, c.Salt)
	if err != nil {
		return "", failed
	}
	value, err := aead.Open(nil, nil, c.Data, context)
	if err != nil || strings.TrimSpace(string(value)) == "" {
		return "", failed
	}
	defer clear(value)
	return string(value), nil
}
