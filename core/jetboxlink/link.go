// Package jetboxlink разбирает ссылку подключения из Кабинета.
//
// Контракт формата — Antigravity/JetBox_iOS/LINK-CONTRACT.md (ред. 1.1).
// Это перенос JetBoxLink.swift из iOS-клиента один в один: те же правила,
// те же исходы. Ключ и параметры живут во ФРАГМЕНТЕ (после `#`), фрагмент
// не уходит на сервер, поэтому setup key не попадает в логи веб-сервера.
package jetboxlink

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	// UniversalLinkHost — домен Кабинета (ссылки он выдаёт на нём; приложение принимает
	// подписанную ссылку с любым хостом).
	UniversalLinkHost = "box.jet-net.net"
	// UniversalLinkPath — путь ссылки Кабинета (`/connect`).
	UniversalLinkPath = "/connect"
	// CustomScheme — своя схема; на компьютере это основной вход.
	CustomScheme = "jetbox"
	// DefaultManagementURL — страховка для старых ссылок без `m=`.
	DefaultManagementURL = "https://netbird.jet-net.net"
	// AppAPIBase — API приложения в Кабинете (вход по рабочей почте, «Выйти», «Удалить аккаунт»;
	// контракт — VPN_Box docs/product/06-cabinet.md, «2а. API приложения: вход по email»).
	// Один адрес на сборку, как JetBoxConfig.APP_API_BASE в Android.
	AppAPIBase = "https://box.jet-net.net/api/app/v1/"
	// AccountDeleteURL — веб-страница удаления аккаунта для подключённых по ссылке (токена
	// приложения нет), как JetBoxConfig.ACCOUNT_DELETE_URL в Android.
	AccountDeleteURL = "https://box.jet-net.net/account/delete"
)

// Payload — полезная нагрузка ссылки.
type Payload struct {
	// SetupKey: 36 символов, валидный UUID. Целиком нигде не показывается.
	SetupKey string
	// ManagementURL всегда https, без хвостового слэша.
	ManagementURL string
	// ExitNode — Network ID маршрута-выхода коробки, пусто если не прислан.
	ExitNode string
	// BoxName — человекочитаемое имя коробки, пусто если не прислано.
	BoxName string
	// DeviceToken — токен устройства из облачной ссылки Кабинета (`t=`): свой на
	// каждое устройство, «Новая ссылка» в Кабинете выдаёт новый. Секрет: целиком
	// не показывается и не хранится; в удостоверение не входит (LINK-CONTRACT 1.3 §2.11).
	DeviceToken string
	// Platform — кабинетный параметр `p` («что подключаем», например windows).
	// На поведение приложения не влияет (LINK-CONTRACT §2.8).
	Platform string
	// NoDefaultExit — `x=0` (LINK-CONTRACT 1.2 §2.10): после подключения выход не включать
	// и не выбирать; любое другое значение или отсутствие — обычный выбор выхода (§4.3).
	NoDefaultExit bool
	// Fragment — исходный фрагмент ссылки (всё после `#`, как пришёл, с `s`), только у ссылки
	// с верной подписью JetBox safety: служба проверяет подпись сама (патч 0009, метаданные
	// gRPC `jetbox-link`, core/daemonclient.WithLink). СЕКРЕТ — в нём setup key: в журнал не
	// писать, на диск не класть, живёт в памяти на время подключения.
	Fragment string
}

// String — без ключа и фрагмента: Payload нельзя случайно напечатать целиком.
func (p Payload) String() string {
	return "jetboxlink.Payload{" + p.ManagementURL + " key " + p.MaskedKey() + "}"
}

// GoString — то же для %#v.
func (p Payload) GoString() string { return p.String() }

// Signed — у ссылки была верная подпись JetBox safety.
func (p Payload) Signed() bool { return p.Fragment != "" }

// Outcome — исход разбора.
type Outcome int

const (
	// NotOurs — не наша ссылка.
	NotOurs Outcome = iota
	// Broken — ссылка наша, но испорчена: «Ссылка повреждена», в сеть не идём.
	Broken
	// OK — ссылка наша и разобрана.
	OK
	// Unsigned — JetBox safety: у ссылки нет подписи `s`, она неверна или в ссылке повтор
	// параметра. «Эта ссылка не от JetBox» до любого действия и до вопроса о замене, в
	// службу не идём (как Android 1.0.6 и iOS 25). Подписанной ссылке разрешён любой сервер
	// в `m` (решение владельца 26.11.2026, как на телефонах): маски в приложении больше нет.
	Unsigned
)

var uuidRe = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// MaskedKey — маска ключа для экрана и логов: видны только последние 4 символа.
func (p Payload) MaskedKey() string {
	if len(p.SetupKey) <= 4 {
		return "••••"
	}
	return strings.Repeat("•", 8) + "…" + p.SetupKey[len(p.SetupKey)-4:]
}

// DisplayName — что показать клиенту как имя его коробки.
func (p Payload) DisplayName() string {
	if p.BoxName != "" {
		return p.BoxName
	}
	if p.ExitNode != "" {
		return p.ExitNode
	}
	if u, err := url.Parse(p.ManagementURL); err == nil && u.Hostname() != "" {
		return u.Hostname()
	}
	return p.ManagementURL
}

// BoxIdentity — удостоверение подключения (LINK-CONTRACT 1.3 §2.11, общие векторы —
// testdata/identity.json) для вопроса о замене подключения:
//   - есть выход `e` — `хост(m)|e|n` (без n — `хост|e|`): облачные абоненты делят один e
//     (cl-…), различает их n; «Новая ссылка» той же коробки n не меняет;
//   - иначе есть имя `n` — `хост(m)|n:<n>` (старые ссылки без e);
//   - иначе — `хост(m)|`.
//
// Хост — в нижнем регистре, без порта. Токен устройства `t` не входит: он меняется при
// «Новой ссылке». Сравнивать удостоверения — SameIdentity (старые записи без n).
// Новая ли личность устройства (ключ WireGuard), решает не она, а KeyFingerprint.
func (p Payload) BoxIdentity() string {
	f := p.IdentityFields()
	switch {
	case f.Exit != "":
		return f.Host + "|" + f.Exit + "|" + f.Name
	case f.Name != "":
		return f.Host + "|n:" + f.Name
	}
	return f.Host + "|"
}

// IdentityFields — части удостоверения: хост management, выход e, имя n. Known=false —
// запись, по которой судить нельзя (облако 1.0.5 `хост|t:…`: e и n неизвестны).
type IdentityFields struct {
	Host, Exit, Name string
	Known            bool
}

// IdentityFields — части удостоверения ссылки.
func (p Payload) IdentityFields() IdentityFields {
	host := strings.ToLower(p.ManagementURL)
	if u, err := url.Parse(p.ManagementURL); err == nil && u.Hostname() != "" {
		host = strings.ToLower(u.Hostname())
	}
	host = strings.TrimSuffix(host, ".") // FQDN с точкой — тот же хост
	return IdentityFields{Host: host, Exit: p.ExitNode, Name: p.BoxName, Known: true}
}

// ParseIdentity — части сохранённого удостоверения в любом формате, что писали
// приложения: `хост|e|n` (1.0.6), `хост|e` (до 1.0.6 — без n), `хост|n:<n>`, `хост|`,
// `хост|t:<отпечаток>` (облако 1.0.5 — неизвестно). n может содержать «|».
func ParseIdentity(id string) IdentityFields {
	host, rest, _ := strings.Cut(id, "|")
	f := IdentityFields{Host: strings.TrimSuffix(host, "."), Known: true}
	switch {
	case rest == "":
	case strings.HasPrefix(rest, "n:"):
		f.Name = strings.TrimPrefix(rest, "n:")
	case strings.HasPrefix(rest, "t:"):
		f.Known = false
	default:
		f.Exit, f.Name, _ = strings.Cut(rest, "|")
	}
	return f
}

// SharedExit — выход общий для многих абонентов (облако: префикс `cl-`, LINK-CONTRACT
// 1.3 §2.11): по нему одному подключения не различить.
func SharedExit(e string) bool { return strings.HasPrefix(e, "cl-") }

// SameIdentity — запись и ссылка — одно подключение (без вопроса о замене):
// хост и e совпадают; n сравнивается (с учётом регистра), если он есть у обоих; если n
// нет у записи (старый формат `хост|e`) или у ссылки, сравнение без n — только для
// своего e коробки: общий e (cl-…) без n — «неизвестно», значит, вопрос. Без e — по
// хосту и n (`хост|n:<n>`, `хост|`). Запись облака 1.0.5 (`хост|t:…`) — неизвестно.
func SameIdentity(stored, link IdentityFields) bool {
	if !stored.Known || !link.Known || stored.Host != link.Host || stored.Exit != link.Exit {
		return false
	}
	if stored.Exit == "" || (stored.Name != "" && link.Name != "") {
		return stored.Name == link.Name
	}
	return !SharedExit(stored.Exit)
}

// KeyFingerprint — отпечаток setup key: по нему отличаем «та же ссылка» от «новая
// ссылка», не храня сам ключ. Как JetBoxIdentity.fingerprint(of:) в iOS: регистр
// UUID не важен.
func (p Payload) KeyFingerprint() string {
	return Fingerprint(strings.ToLower(p.SetupKey))
}

// Fingerprint — hex первых 16 байт SHA-256 строки (32 символа), как secretFingerprint
// в Android. Регистр не меняет: setup key приводит к нижнему регистру KeyFingerprint.
func Fingerprint(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:16])
}

// Parse разбирает ссылку `jetbox://…#…` или `https://…#…` (хост и путь любые) с проверкой
// подписи JetBox safety открытыми ключами PublicKeys.
func Parse(raw string) (Payload, Outcome) { return ParseWith(raw, ParseOptions{}) }

// ParseTrusted — ссылка из ответа `login/verify` (TLS, наш Кабинет): подпись не нужна, как
// `handle(url, trusted = true)` в Android. Fragment заполняется, только если подпись всё же
// верна (Кабинет подписывает и connect_url) — тогда её проверит и служба.
func ParseTrusted(raw string) (Payload, Outcome) { return ParseWith(raw, ParseOptions{Trusted: true}) }

// ParseOptions — ключи подписи (nil — PublicKeys; тестам — тестовый ключ векторов) и
// доверенный источник (ответ verify).
type ParseOptions struct {
	Keys    []ed25519.PublicKey
	Trusted bool
}

// ParseWith — Parse с ключами и доверием из opts. Порядок проверок — как Android 1.0.6:
// нет фрагмента или ключа `k` — не наша; подпись — Unsigned; кривой ключ или адрес
// management — Broken.
func ParseWith(raw string, opts ParseOptions) (Payload, Outcome) {
	raw = strings.TrimSpace(raw)
	if !isJetBoxURL(raw) {
		return Payload{}, NotOurs
	}

	// Фрагмент — как он есть в исходной строке (после первого `#`): по нему считается подпись.
	// Декодируем сами, по одному разу на значение — как percentEncodedFragment в iOS.
	_, frag, _ := strings.Cut(raw, "#")
	if frag == "" {
		return Payload{}, NotOurs
	}

	params := parameters(frag)

	key := params["k"]
	if key == "" {
		return Payload{}, NotOurs
	}
	keys := opts.Keys
	if keys == nil {
		keys = PublicKeys()
	}
	signed := VerifyFragment(frag, keys)
	if !signed && !opts.Trusted {
		return Payload{}, Unsigned
	}
	if !IsValidSetupKey(key) {
		return Payload{}, Broken
	}
	mgmt, ok := openManagement(params["m"])
	if !ok {
		return Payload{}, Broken
	}

	p := Payload{
		SetupKey:      key,
		ManagementURL: mgmt,
		ExitNode:      params["e"],
		BoxName:       params["n"],
		DeviceToken:   params["t"],
		Platform:      params["p"],
		NoDefaultExit: params["x"] == "0",
	}
	if signed {
		p.Fragment = frag
	}
	return p, OK
}

// IsValidSetupKey — формат NetBird: ровно 36 символов и валидный UUID.
func IsValidSetupKey(key string) bool {
	return len(key) == 36 && uuidRe.MatchString(key)
}

// isJetBoxURL — своя схема или https/http с ЛЮБЫМ хостом и путём (решение владельца 26.11.2026,
// как isJetBoxUrl Android с JetBox safety): ссылкой подключения её делает фрагмент с ключом `k`
// и верной подписью. Фрагмент и query отрезаются до разбора: хвосты мессенджеров в query
// (`?utm=a|b c`) не делают ссылку «чужой». Windows отдаёт и `jetbox:connect#…` (opaque).
func isJetBoxURL(raw string) bool {
	head, _, _ := strings.Cut(raw, "#")
	head, _, _ = strings.Cut(head, "?")
	u, err := url.Parse(head)
	if err != nil {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case CustomScheme, "https", "http":
		return true
	}
	return false
}

// parameters разбирает `k=…&m=…&e=…`. Имена регистронезависимы, значения
// percent-декодируются, `+` остаётся плюсом, неизвестные параметры игнорируются.
func parameters(fragment string) map[string]string {
	result := map[string]string{}
	for _, pair := range strings.Split(fragment, "&") {
		if pair == "" {
			continue
		}
		name, value, found := strings.Cut(pair, "=")
		if !found {
			continue
		}
		name = strings.ToLower(name)
		if name == "" {
			continue
		}
		if _, dup := result[name]; dup {
			continue
		}
		result[name] = strings.TrimSpace(percentDecode(value))
	}
	return result
}

// percentDecode — `%XX` в байты, затем строгий UTF-8; `+` остаётся плюсом. Битый `%` или
// невалидный UTF-8 — исходная строка (как percentDecode в Android и removingPercentEncoding
// в iOS). Одно и то же декодирование для разбора и для сообщения подписи.
func percentDecode(raw string) string {
	if !strings.Contains(raw, "%") {
		return raw
	}
	dec, err := url.PathUnescape(raw)
	if err != nil || !utf8.ValidString(dec) {
		return raw
	}
	return dec
}

// openManagement — адрес management подписанной ссылки по тому же правилу, что служба (патч 0009,
// jetboxParseManagement): только `https://хост[:порт]`; хост — имя из `[a-z0-9.-]` без пустых меток
// (IDN — только punycode) или IP-адрес; без логина, пути (кроме «/»), query и фрагмента; порт 1–65535.
// Маски *.jet-net.net нет (решение владельца 26.11.2026). Нормализуется: пробелы по краям,
// регистр, одна завершающая точка хоста (находка Android), «/» в конце, ведущие нули порта.
// Пусто — сервер по умолчанию. Не по правилу — false: ссылка повреждена, к службе не идём.
func openManagement(value string) (string, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return DefaultManagementURL, true
	}
	u, err := url.Parse(value)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Opaque != "" {
		return "", false
	}
	if u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.Contains(value, "#") {
		return "", false
	}
	if u.Path != "" && u.Path != "/" {
		return "", false
	}
	if strings.HasSuffix(u.Host, ":") { // «host:» — двоеточие без порта
		return "", false
	}
	port := ""
	if p := u.Port(); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 {
			return "", false
		}
		port = ":" + strconv.Itoa(n)
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if host == "" {
		return "", false
	}
	if ip := net.ParseIP(host); ip != nil {
		if strings.Contains(host, ":") {
			return "https://[" + host + "]" + port, true
		}
		return "https://" + host + port, true
	}
	for _, r := range host {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '.') {
			return "", false
		}
	}
	for _, label := range strings.Split(host, ".") {
		if label == "" {
			return "", false
		}
	}
	return "https://" + host + port, true
}
