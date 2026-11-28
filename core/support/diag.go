package support

import (
	"bytes"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"
	"time"
	"unicode/utf8"
)

// LogLines — сколько последних строк журнала идёт в диагностику.
const LogLines = 50

// Diag — состояние для поддержки (§2.3). Только то, что нужно для разбора.
type Diag struct {
	Platform string // windows | macos
	Version  string // «1.0.8 (18)»
	OS       string // «Windows 10.0.19045» / «macOS 15.6»
	Lang     string

	Login     string // email | link | none
	EmailMask string // ab***@домен; пусто — неизвестна
	HasToken  bool

	Tunnel    string // состояние службы как есть (Connected, Idle, …); пусто — служба не отвечает
	Protected bool   // «Под защитой»
	HomeMs    int64  // -1 — не мерили
	Relayed   bool
	Since     time.Time // в сети с; ноль — не в сети
	Exit      string    // имя выбранного выхода
	NoExit    bool      // x=0 — «без выхода»
	DNS       string    // dnscheck.Result; пусто — не проверяли
	DoH       string    // признак DoH-политики; пусто — не проверяли (десктоп, эта итерация)

	Log []string // строки журнала уже после Filter
}

// Text — диагностика текстом: она же показывается в «Что входит в диагностику» и уходит.
func (d Diag) Text(now time.Time) string {
	var b strings.Builder
	line := func(k, v string) { fmt.Fprintf(&b, "%s: %s\n", k, v) }
	yn := func(v bool) string {
		if v {
			return "yes"
		}
		return "no"
	}
	or := func(v, def string) string {
		if v == "" {
			return def
		}
		return v
	}
	line("app", fmt.Sprintf("JetBox %s %s", d.Platform, d.Version))
	line("os", or(d.OS, "?"))
	line("lang", or(d.Lang, "?"))
	line("login", or(d.Login, "none"))
	line("email", or(d.EmailMask, "unknown"))
	line("app token", yn(d.HasToken))
	line("service", or(d.Tunnel, "not responding"))
	line("protected", yn(d.Protected))
	if d.HomeMs >= 0 {
		line("home", fmt.Sprintf("answers, %d ms", d.HomeMs))
	} else {
		line("home", "not measured")
	}
	switch {
	case !d.Protected:
	case d.Relayed:
		line("connection", "relay")
	default:
		line("connection", "direct")
	}
	if !d.Since.IsZero() {
		line("online", now.Sub(d.Since).Round(time.Second).String())
	}
	line("exit", or(d.Exit, "none"))
	line("no exit (x=0)", yn(d.NoExit))
	switch d.DNS {
	case "skipped":
		line("dns check", "skipped (no exit)")
	default:
		line("dns check", or(d.DNS, "not checked"))
	}
	line("doh policy", or(d.DoH, "not checked"))
	return withLog(b.String(), d.Log, MaxText)
}

// MaxText — предел диагностики в символах (поле diagnostics Кабинета, §3а).
const MaxText = 16000

// logHeader — заголовок журнала в тексте диагностики.
const logHeader = "\nlog (last %d lines):\n"

// withLog — head и самые свежие строки журнала, сколько влезет в max символов: при нехватке
// места отбрасываются старые строки (из начала), счётчик в заголовке — по оставшимся.
func withLog(head string, log []string, max int) string {
	for k := len(log); k > 0; k-- {
		tail := log[len(log)-k:]
		t := head + fmt.Sprintf(logHeader, k) + strings.Join(tail, "\n") + "\n"
		if utf8.RuneCountInString(t) <= max {
			return t
		}
	}
	return head
}

// tailBytes — сколько байт с конца журнала читать (50 строк с запасом).
const tailBytes = 64 << 10

// Tail — последние n строк файла после Filter(hosts…). Нет файла — пусто.
func Tail(path string, n int, hosts ...string) []string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	if fi, err := f.Stat(); err == nil && fi.Size() > tailBytes {
		_, _ = f.Seek(fi.Size()-tailBytes, io.SeekStart)
	}
	data, _ := io.ReadAll(io.LimitReader(f, tailBytes))
	data = bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if len(data) >= tailBytes && len(lines) > 0 {
		lines = lines[1:] // первая строка обрезана посередине
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	out := make([]string, 0, len(lines))
	for _, l := range lines {
		if l != "" {
			out = append(out, Filter(l, hosts...))
		}
	}
	return out
}

// MaxMailto — предел длины ссылки mailto: Windows (ShellExecute → Outlook, «Почта») и часть
// клиентов режут длиннее ~2000 символов. Полный текст — кнопкой «Скопировать диагностику».
const MaxMailto = 1900

// Mailto — ссылка на письмо в поддержку: тема, текст человека и диагностика, сколько влезет
// в MaxMailto (старые строки журнала отбрасываются целиком, свежие остаются).
func Mailto(to, subject, message, diag string) string {
	build := func(body string) string {
		q := url.Values{}
		q.Set("subject", subject)
		q.Set("body", body)
		// mailto (RFC 6068) кодирует пробел как %20, не «+».
		return "mailto:" + to + "?" + strings.ReplaceAll(q.Encode(), "+", "%20")
	}
	body := strings.TrimSpace(message)
	if diag != "" {
		body += "\n\n---\n" + diag
	}
	u := build(body)
	if len(u) <= MaxMailto || diag == "" {
		return u
	}
	// Не влезло — сначала старые строки журнала (свежие — в конце), затем журнал целиком.
	head, log := diag, []string(nil)
	if i := strings.Index(diag, "\nlog (last "); i >= 0 {
		head = diag[:i]
		if j := strings.Index(diag[i+1:], "\n"); j >= 0 {
			log = strings.Split(strings.TrimRight(diag[i+1+j+1:], "\n"), "\n")
		}
	}
	msg := strings.TrimSpace(message) + "\n\n---\n"
	for k := len(log); k >= 0; k-- {
		body := head
		if k > 0 {
			body = head + fmt.Sprintf(logHeader, k) + strings.Join(log[len(log)-k:], "\n") + "\n"
		}
		if u = build(msg + body); len(u) <= MaxMailto {
			return u
		}
	}
	// Не влез и голый текст человека — режем его (полный текст — в окне, его можно скопировать).
	if u = build(strings.TrimSpace(message)); len(u) <= MaxMailto {
		return u
	}
	rs := []rune(strings.TrimSpace(message))
	for len(rs) > 0 {
		if u = build(string(rs) + "…"); len(u) <= MaxMailto {
			return u
		}
		rs = rs[:len(rs)*9/10]
	}
	return build("")
}
