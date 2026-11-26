// Package linktest — подпись ссылок ТЕСТОВЫМ ключом векторов JetBox safety (закрытая часть —
// байты 0x00..0x1f, не боевой; testdata/link-signature-vectors.json). Только для тестов:
// приложение этот пакет не импортирует, и тестовый ключ приложение не принимает.
package linktest

import (
	"crypto/ed25519"
	"encoding/base64"
	"strings"

	"github.com/dsm150/jetbox-desktop/core/jetboxlink"
)

func seed() []byte {
	s := make([]byte, ed25519.SeedSize)
	for i := range s {
		s[i] = byte(i)
	}
	return s
}

var private = ed25519.NewKeyFromSeed(seed())

// PublicKey — открытая часть тестового ключа.
func PublicKey() ed25519.PublicKey { return private.Public().(ed25519.PublicKey) }

// Keys — список ключей для jetboxlink.ParseOptions и controller.Options.
func Keys() []ed25519.PublicKey { return []ed25519.PublicKey{PublicKey()} }

// Sign дописывает к ссылке `&s=` — подпись фрагмента тестовым ключом. Без фрагмента — как есть.
func Sign(raw string) string {
	base, frag, ok := strings.Cut(raw, "#")
	if !ok || frag == "" {
		return raw
	}
	// Сообщение строит сам jetboxlink: подставляем пустышку s нужной длины.
	dummy := base64.RawURLEncoding.EncodeToString(make([]byte, ed25519.SignatureSize))
	msg, _, good := jetboxlink.SignedMessage(frag + "&s=" + dummy)
	if !good {
		return raw
	}
	sig := base64.RawURLEncoding.EncodeToString(ed25519.Sign(private, msg))
	return base + "#" + frag + "&s=" + sig
}
