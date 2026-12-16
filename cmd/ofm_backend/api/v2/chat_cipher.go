package v2

import (
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"io"

	"golang.org/x/crypto/chacha20poly1305"
)

type messageCipher struct {
	aeads []cipher.AEAD
	rand  io.Reader
}

func newMessageCipher(secret string, legacySecrets ...string) MessageCipher {
	secrets := append([]string{secret}, legacySecrets...)
	aeads := make([]cipher.AEAD, 0, len(secrets))
	seen := make(map[string]struct{}, len(secrets))
	for _, key := range secrets {
		if key == "" {
			continue
		}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		sum := sha256.Sum256([]byte(key))
		aead, err := chacha20poly1305.New(sum[:])
		if err != nil {
			panic(err)
		}
		aeads = append(aeads, aead)
	}
	if len(aeads) == 0 {
		panic("chat message cipher requires at least one key")
	}
	return &messageCipher{aeads: aeads, rand: rand.Reader}
}

func (c *messageCipher) Encrypt(plain string) (string, error) {
	aead := c.aeads[0]
	nonce := make([]byte, aead.NonceSize())
	if _, err := io.ReadFull(c.rand, nonce); err != nil {
		return "", err
	}
	out := aead.Seal(nonce, nonce, []byte(plain), nil)
	return base64.RawURLEncoding.EncodeToString(out), nil
}

func (c *messageCipher) Decrypt(ciphertext string) (string, error) {
	raw, err := base64.RawURLEncoding.DecodeString(ciphertext)
	if err != nil {
		return "", err
	}
	var lastErr error
	for _, aead := range c.aeads {
		if len(raw) < aead.NonceSize() {
			lastErr = io.ErrUnexpectedEOF
			continue
		}
		nonce := raw[:aead.NonceSize()]
		payload := raw[aead.NonceSize():]
		plain, err := aead.Open(nil, nonce, payload, nil)
		if err == nil {
			return string(plain), nil
		}
		lastErr = err
	}
	return "", lastErr
}
