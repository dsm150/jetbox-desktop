// Package support — «Помощь»: диагностика для поддержки и фильтр журнала (спека VPN_Box
// 2026-11-28-app-help-and-dns-check-design.md §2.3).
//
// В диагностику не попадают: ключи WireGuard, setup-key, app_token, подписи `s`, полная ссылка
// подключения, адрес management, публичные IP (маска), почта (маска). Фильтр — последний рубеж:
// app.log уже вырезает ссылки с ключом (app/applog.go), здесь — всё остальное и ссылки ещё раз.
package support

import (
	"net/netip"
	"regexp"
	"strings"
)

var (
	// Ссылка с фрагментом: фрагмент (k, m, e, n, s, …) целиком — прочь, схема и хост остаются.
	reFragment = regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.-]*:(?://)?[^\s"'<>#]*)#[^\s"'<>]*`)
	// Параметры-секреты в любом виде (k=…, s=…, token=…, key=…), в том числе после маски applog.
	reParam = regexp.MustCompile(`(?i)\b(k|s|m|e|setup[_-]?key|setupkey|key|token|app_token|password|psk|private[_-]?key)=([^\s&"'<>,;]+)`)
	// Токен устройства Кабинета: jbd_ + token_urlsafe(32).
	reDeviceToken = regexp.MustCompile(`jbd_[A-Za-z0-9_\-]+`)
	// Bearer-токен.
	reBearer = regexp.MustCompile(`(?i)\bbearer\s+[^\s"'<>,;]+`)
	// UUID — так выглядит setup key (и ID профилей: их тоже не жалко).
	reUUID = regexp.MustCompile(`(?i)\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b`)
	// Ключ WireGuard — 44 символа base64 с «=» на конце.
	reWGKey = regexp.MustCompile(`[A-Za-z0-9+/]{43}=`)
	// Длинные непрозрачные строки (токены, подписи, hex-отпечатки): 32+ символов base64url/hex;
	// «/» не входит — иначе пути Go и файлов слипаются в одну строку.
	reOpaque = regexp.MustCompile(`[A-Za-z0-9_\-]{32,}={0,2}`)
	// Доменное имя (строчными): хосты management прежних и чужих коробок тоже — <host>.
	reHost  = regexp.MustCompile(`\b(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+([a-z]{2,24})\b`)
	reEmail = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)
	reIPv4  = regexp.MustCompile(`\b\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3}\b`)
	reIPv6  = regexp.MustCompile(`(?i)\b[0-9a-f]{0,4}(?::[0-9a-f]{0,4}){2,7}\b|::[0-9a-f]{1,4}(?::[0-9a-f]{0,4}){0,6}\b`)
)

// keepHosts — имена, которые не секрет и нужны для разбора: Кабинет и сайт JetBox (и их
// поддомены, в том числе канарейка), пути Go в трассировках.
var keepHosts = []string{"jet-net.net", "github.com", "golang.org", "google.golang.org", "wails.localhost"}

// fileExt — «домены», которые на деле имена файлов (app.log, box.json, flow.go).
var fileExt = map[string]bool{
	"log": true, "json": true, "go": true, "exe": true, "dll": true, "txt": true, "bin": true, "pkg": true,
	"app": true, "tsx": true, "ts": true, "js": true, "css": true, "html": true, "png": true, "plist": true,
	"sock": true, "yaml": true, "yml": true, "md": true, "sh": true, "nsi": true, "icns": true, "tmp": true,
}

// maskHost — доменное имя → <host>, кроме keepHosts и имён файлов.
func maskHost(h string) string {
	if i := strings.LastIndexByte(h, '.'); i >= 0 && fileExt[h[i+1:]] {
		return h
	}
	for _, k := range keepHosts {
		if h == k || strings.HasSuffix(h, "."+k) {
			return h
		}
	}
	return "<host>"
}

// maskHosts — maskHost для каждого имени, кроме домена почты (после «@» — он уже в маске почты).
func maskHosts(line string) string {
	var b strings.Builder
	last := 0
	for _, m := range reHost.FindAllStringIndex(line, -1) {
		if m[0] > 0 && line[m[0]-1] == '@' {
			continue
		}
		b.WriteString(line[last:m[0]])
		b.WriteString(maskHost(line[m[0]:m[1]]))
		last = m[1]
	}
	b.WriteString(line[last:])
	return b.String()
}

// cgnat — адреса меша NetBird (100.64.0.0/10): не публичные, нужны для разбора.
var cgnat = netip.MustParsePrefix("100.64.0.0/10")

// Filter — строка журнала без секретов. hosts — имена, которые надо скрыть целиком (хост
// management текущей коробки, в любом регистре); пустые пропускаются. Прочие доменные имена
// (строчными) — <host>, кроме keepHosts: в журнале бывают хосты прежних и чужих коробок.
func Filter(line string, hosts ...string) string {
	for _, h := range hosts {
		if h = strings.TrimSpace(h); h != "" {
			line = replaceFold(line, h, "<management>")
		}
	}
	line = reFragment.ReplaceAllString(line, "$1#<…>")
	line = reParam.ReplaceAllString(line, "$1=<…>")
	line = reDeviceToken.ReplaceAllString(line, "jbd_<…>")
	line = reBearer.ReplaceAllString(line, "Bearer <…>")
	line = reEmail.ReplaceAllStringFunc(line, MaskEmail)
	line = maskHosts(line)
	line = reUUID.ReplaceAllString(line, "<uuid>")
	line = reWGKey.ReplaceAllString(line, "<key>")
	line = reOpaque.ReplaceAllStringFunc(line, func(s string) string {
		if isWordy(s) {
			return s
		}
		return "<…>"
	})
	line = reIPv4.ReplaceAllStringFunc(line, maskIP)
	line = reIPv6.ReplaceAllStringFunc(line, maskIP)
	return line
}

// isWordy — длинное «слово» из букв и дефисов/подчёркиваний (имя функции, путь Go) без цифр —
// не секрет: у токенов и ключей цифры есть почти всегда.
func isWordy(s string) bool {
	return !strings.ContainsAny(s, "0123456789")
}

// maskIP — публичный адрес маской: IPv4 `*.*.*.17`, IPv6 `<ipv6>`. Частные, меш (100.64/10),
// локальные, служебные — как есть. Не адрес — как есть.
func maskIP(s string) string {
	a, err := netip.ParseAddr(s)
	if err != nil {
		return s
	}
	a = a.Unmap()
	if a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast() || a.IsLinkLocalMulticast() ||
		a.IsMulticast() || a.IsUnspecified() || cgnat.Contains(a) || a == netip.MustParseAddr("192.0.2.53") {
		return s
	}
	if a.Is4() {
		b := a.As4()
		return "*.*.*." + itoa(int(b[3]))
	}
	return "<ipv6>"
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [3]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

// MaskEmail — `ab***@домен`: две первые буквы имени (одна, если имя короче трёх).
func MaskEmail(e string) string {
	name, domain, ok := strings.Cut(strings.TrimSpace(e), "@")
	if !ok || name == "" || domain == "" {
		return ""
	}
	r := []rune(name)
	keep := 2
	if len(r) < 3 {
		keep = 1
	}
	return string(r[:keep]) + "***@" + domain
}

// replaceFold — все вхождения sub без учёта регистра (ASCII).
func replaceFold(s, sub, with string) string {
	ls, lsub := strings.ToLower(s), strings.ToLower(sub)
	if !strings.Contains(ls, lsub) || len(ls) != len(s) {
		return strings.ReplaceAll(s, sub, with)
	}
	var b strings.Builder
	for {
		i := strings.Index(ls, lsub)
		if i < 0 {
			b.WriteString(s)
			return b.String()
		}
		b.WriteString(s[:i])
		b.WriteString(with)
		s, ls = s[i+len(sub):], ls[i+len(sub):]
	}
}
