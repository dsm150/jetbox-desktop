package jetboxlink

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"sort"
	"strings"
)

// JetBox safety — подпись ссылки подключения (спека VPN_Box
// docs/superpowers/specs/2026-11-23-link-signature-design.md; порт JetBoxLinkSignature.kt
// Android 1.0.6 и iOS 25; Кабинет — cabinet/app/linksign.py).
//
// `s` = base64url без «=» от Ed25519 по сообщению "JetBox safety v1\n" + "имя=значение\n" для
// каждого параметра фрагмента, кроме `s`, по возрастанию имени (байты UTF-8). Имя — как в
// ссылке (Кабинет пишет имена в нижнем регистре), значение — после percent-decoding, без
// обрезки пробелов. Подпись — только параметр `s` в нижнем регистре (как служба 0009 и Кабинет).
// Повтор любого имени без учёта регистра (как разбор ссылки), в том числе двух `s` или `s` и
// `S`, — ссылка недействительна. Хост и путь ссылки в подпись не входят. Шифрования
// нет — только проверка подлинности.

// MessagePrefix — начало подписанного сообщения.
const MessagePrefix = "JetBox safety v1\n"

// publicKeysB64 — JetBox safety: открытые части ключа подписи ссылок (Ed25519, сырые 32
// байта, base64). Подпись верна, если сходится с любой. Закрытые — только на наших серверах;
// резервная — на случай утечки основной. Тестовый ключ векторов сюда не попадает.
var publicKeysB64 = []string{
	"prLMY2riAVq0e1nuydlSO3FOFedlsNvxjKXsHUl8/Tg=", // JetBox safety: основная
	"Lr8e8586oEZnBZqS678ipTemL050ha5OUIG6mqGyLu0=", // JetBox safety: резервная
}

var publicKeys = mustKeys(publicKeysB64)

func mustKeys(list []string) []ed25519.PublicKey {
	out := make([]ed25519.PublicKey, 0, len(list))
	for _, s := range list {
		raw, err := base64.StdEncoding.DecodeString(s)
		if err != nil || len(raw) != ed25519.PublicKeySize {
			panic("jetboxlink: кривой открытый ключ JetBox safety")
		}
		out = append(out, ed25519.PublicKey(raw))
	}
	return out
}

// PublicKeys — открытые ключи JetBox safety (копия).
func PublicKeys() []ed25519.PublicKey {
	return append([]ed25519.PublicKey(nil), publicKeys...)
}

// SignedMessage — сообщение и подпись из сырого фрагмента (без «#»). ok=false — подписи нет,
// она не 64 байта или не base64url, есть повтор имени, пара без «=» или с пустым именем.
func SignedMessage(fragment string) (message, signature []byte, ok bool) {
	type field struct{ name, value string }
	seen := map[string]bool{}
	var fields []field
	for _, pair := range strings.Split(fragment, "&") {
		if pair == "" {
			continue
		}
		name, rawValue, found := strings.Cut(pair, "=")
		if !found || name == "" {
			return nil, nil, false
		}
		lower := strings.ToLower(name)
		if seen[lower] {
			return nil, nil, false
		}
		seen[lower] = true
		value := percentDecode(rawValue)
		// Подпись — только `s` в нижнем регистре, как служба и Кабинет: `S=` — обычный параметр.
		if name == "s" {
			sig, good := base64URLDecode(value)
			if !good || len(sig) != ed25519.SignatureSize {
				return nil, nil, false
			}
			signature = sig
			continue
		}
		fields = append(fields, field{name, value})
	}
	if signature == nil {
		return nil, nil, false
	}
	// Сравнение строк Go — побайтное (UTF-8), как в Кабинете и Android.
	sort.Slice(fields, func(i, j int) bool { return fields[i].name < fields[j].name })
	var b bytes.Buffer
	b.WriteString(MessagePrefix)
	for _, f := range fields {
		b.WriteString(f.name)
		b.WriteByte('=')
		b.WriteString(f.value)
		b.WriteByte('\n')
	}
	return b.Bytes(), signature, true
}

// VerifyFragment — подпись фрагмента сходится с одним из keys.
func VerifyFragment(fragment string, keys []ed25519.PublicKey) bool {
	msg, sig, ok := SignedMessage(fragment)
	if !ok {
		return false
	}
	for _, k := range keys {
		if len(k) == ed25519.PublicKeySize && ed25519.Verify(k, msg, sig) {
			return true
		}
	}
	return false
}

// base64URLDecode — base64url без «=»: только алфавит `A–Z a–z 0–9 - _`.
func base64URLDecode(s string) ([]byte, bool) {
	if s == "" {
		return nil, false
	}
	for _, r := range s {
		if !(r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return nil, false
		}
	}
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return nil, false
	}
	return raw, true
}
