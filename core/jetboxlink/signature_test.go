package jetboxlink_test

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/dsm150/jetbox-desktop/core/jetboxlink"
	"github.com/dsm150/jetbox-desktop/core/jetboxlink/linktest"
)

const testKey = "0EF79C2F-1A34-4B21-9C0D-1BF529332998" // выдуманный

type vectors struct {
	TestPublicKey string `json:"test_public_key_b64"`
	Cases         []struct {
		Name       string `json:"name"`
		Link       string `json:"link"`
		Valid      bool   `json:"valid"`
		MessageB64 string `json:"message_b64"`
	} `json:"cases"`
}

func loadVectors(t *testing.T) (vectors, ed25519.PublicKey) {
	t.Helper()
	raw, err := os.ReadFile("testdata/link-signature-vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var v vectors
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	pub, err := base64.StdEncoding.DecodeString(v.TestPublicKey)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		t.Fatalf("тестовый ключ: %v", err)
	}
	if len(v.Cases) < 9 {
		t.Fatalf("векторов %d", len(v.Cases))
	}
	return v, pub
}

func fragment(link string) string {
	_, f, _ := strings.Cut(link, "#")
	return f
}

// Все векторы спеки 2026-11-23 — те же valid; сообщение — байт в байт.
func TestSignatureVectors(t *testing.T) {
	v, pub := loadVectors(t)
	keys := []ed25519.PublicKey{pub}
	for _, c := range v.Cases {
		if got := jetboxlink.VerifyFragment(fragment(c.Link), keys); got != c.Valid {
			t.Errorf("%s: valid=%v, want %v", c.Name, got, c.Valid)
		}
		if c.MessageB64 != "" {
			want, _ := base64.StdEncoding.DecodeString(c.MessageB64)
			msg, _, ok := jetboxlink.SignedMessage(fragment(c.Link))
			if !ok || string(msg) != string(want) {
				t.Errorf("%s: сообщение\n%q\nwant\n%q", c.Name, msg, want)
			}
		}
		// Боевые ключи тестовую подпись не принимают.
		if jetboxlink.VerifyFragment(fragment(c.Link), jetboxlink.PublicKeys()) {
			t.Errorf("%s: принят боевыми ключами", c.Name)
		}
	}
}

// Хелпер тестов подписывает тем же ключом, что векторы.
func TestLinktestKeyIsVectorKey(t *testing.T) {
	_, pub := loadVectors(t)
	if !pub.Equal(linktest.PublicKey()) {
		t.Fatal("linktest: не тот ключ")
	}
}

// Разбор: подписанная — OK с любым сервером и Fragment; без подписи, с чужой, с повтором — Unsigned.
func TestParseSignedAnyServer(t *testing.T) {
	opts := jetboxlink.ParseOptions{Keys: linktest.Keys()}
	raw := linktest.Sign("jetbox://connect#k=" + testKey + "&m=https%3A%2F%2Fmgmt.other.example%3A33073&e=sv-x&n=X&b=100.64.0.7")
	p, out := jetboxlink.ParseWith(raw, opts)
	if out != jetboxlink.OK || p.ManagementURL != "https://mgmt.other.example:33073" || !p.Signed() || p.Fragment != fragment(raw) {
		t.Fatalf("%v %v", out, p)
	}
	for name, bad := range map[string]string{
		"без подписи": "jetbox://connect#k=" + testKey + "&m=https%3A%2F%2Fnetbird.jet-net.net",
		"дописан x":   raw + "&x=0",
		"два s":       raw + "&s=AAAA",
		"повтор K":    linktest.Sign("jetbox://connect#k="+testKey+"&e=a") + "&K=" + testKey,
		"подменён m":  strings.Replace(raw, "other.example", "evil.example", 1),
		"пара без =":  linktest.Sign("jetbox://connect#k=" + testKey + "&e=a&zz"),
	} {
		if _, out := jetboxlink.ParseWith(bad, opts); out != jetboxlink.Unsigned {
			t.Errorf("%s: %v, want Unsigned", name, out)
		}
	}
	// Подпись верна, ключ кривой — повреждена.
	if _, out := jetboxlink.ParseWith(linktest.Sign("jetbox://connect#k=bad"), opts); out != jetboxlink.Broken {
		t.Errorf("кривой k: %v, want Broken", out)
	}
	// Боевыми ключами (Parse) тестовая подпись — Unsigned.
	if _, out := jetboxlink.Parse(raw); out != jetboxlink.Unsigned {
		t.Fatalf("Parse тестовой подписи: %v", out)
	}
	// Не наша ссылка без k — NotOurs раньше подписи.
	if _, out := jetboxlink.Parse("jetbox://connect#m=x"); out != jetboxlink.NotOurs {
		t.Fatalf("без k: %v", out)
	}
}

// Значение в сообщении — после percent-decoding, без обрезки пробелов, имя — как в ссылке.
func TestSignedMessageRawValuesAndNames(t *testing.T) {
	dummy := base64.RawURLEncoding.EncodeToString(make([]byte, 64))
	msg, _, ok := jetboxlink.SignedMessage("n=%20a%2Bb+c%20&K=1&s=" + dummy)
	if !ok || string(msg) != "JetBox safety v1\nK=1\nn= a+b+c \n" {
		t.Fatalf("%v %q", ok, msg)
	}
	// `S` — не подпись: одна `S` — подписи нет; `s` и `S` — повтор.
	if _, _, ok := jetboxlink.SignedMessage("k=1&S=" + dummy); ok {
		t.Fatal("S= принята за подпись")
	}
	if _, _, ok := jetboxlink.SignedMessage("k=1&s=" + dummy + "&S=" + dummy); ok {
		t.Fatal("s и S — повтор")
	}
	raw := linktest.Sign("jetbox://connect#k=" + testKey)
	if _, out := jetboxlink.ParseWith(strings.Replace(raw, "&s=", "&S=", 1), jetboxlink.ParseOptions{Keys: linktest.Keys()}); out != jetboxlink.Unsigned {
		t.Fatalf("S=: %v", out)
	}
	// Подпись не той длины — недействительна.
	if _, _, ok := jetboxlink.SignedMessage("k=1&s=AAAA"); ok {
		t.Fatal("короткая подпись принята")
	}
}

// Доверенная (ответ verify): без подписи — OK без Fragment; с верной подписью — Fragment есть.
func TestParseTrusted(t *testing.T) {
	plain := "https://box.jet-net.net/connect#k=" + testKey + "&m=https%3A%2F%2Fnetbird.jet-net.net&e=sv-x&n=X"
	p, out := jetboxlink.ParseWith(plain, jetboxlink.ParseOptions{Trusted: true, Keys: linktest.Keys()})
	if out != jetboxlink.OK || p.Signed() {
		t.Fatalf("%v %v", out, p)
	}
	signed := linktest.Sign(plain)
	p, out = jetboxlink.ParseWith(signed, jetboxlink.ParseOptions{Trusted: true, Keys: linktest.Keys()})
	if out != jetboxlink.OK || p.Fragment != fragment(signed) {
		t.Fatalf("%v %v", out, p)
	}
}

// Payload не печатает ключ и фрагмент.
func TestPayloadStringHidesSecrets(t *testing.T) {
	raw := linktest.Sign("jetbox://connect#k=" + testKey + "&t=jbd_secret")
	p, _ := jetboxlink.ParseWith(raw, jetboxlink.ParseOptions{Keys: linktest.Keys()})
	for _, s := range []string{p.String(), p.GoString()} {
		if strings.Contains(s, testKey) || strings.Contains(s, "jbd_secret") || strings.Contains(s, "s=") {
			t.Fatal(s)
		}
	}
}

// Хост и путь любые (решение владельца 26.11.2026, как Android): подписанная — наша; без
// подписи с ключом — Unsigned; без ключа — не наша.
func TestAnyHostAndPath(t *testing.T) {
	opts := jetboxlink.ParseOptions{Keys: linktest.Keys()}
	for _, raw := range []string{
		"https://example.com/connect#k=" + testKey,
		"https://box.jet-net.net.evil.com/anything/else#k=" + testKey,
		"https://box.jet-net.net/#k=" + testKey,
		"http://other.example/connect#k=" + testKey,
		"jetbox://anything#k=" + testKey,
		"jetbox://disconnect/x#k=" + testKey,
		"https://other.example/connect?utm=a|b c#k=" + testKey,
	} {
		if _, out := jetboxlink.ParseWith(linktest.Sign(raw), opts); out != jetboxlink.OK {
			t.Errorf("подписанная %q: %v, want OK", raw, out)
		}
		if out := outcomeSigned(raw); out != jetboxlink.Unsigned {
			t.Errorf("без подписи %q: %v, want Unsigned", raw, out)
		}
	}
	for _, raw := range []string{"https://example.com/connect", "https://example.com/#m=x", "https://example.com/page#section"} {
		if out := outcomeSigned(raw); out != jetboxlink.NotOurs {
			t.Errorf("%q: %v, want NotOurs", raw, out)
		}
	}
}

func outcomeSigned(raw string) jetboxlink.Outcome {
	_, out := jetboxlink.Parse(raw)
	return out
}
