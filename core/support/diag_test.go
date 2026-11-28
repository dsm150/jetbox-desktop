package support

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestDiagText(t *testing.T) {
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	d := Diag{Platform: "windows", Version: "1.0.8 (18)", OS: "Windows 10.0.14393", Lang: "ru",
		Login: "email", EmailMask: "iv***@acme.ru", HasToken: true, Tunnel: "Connected", Protected: true,
		HomeMs: 12, Since: now.Add(-90 * time.Second), Exit: "home", DNS: "bypass", Log: []string{"a", "b"}}
	got := d.Text(now)
	for _, want := range []string{"app: JetBox windows 1.0.8 (18)\n", "email: iv***@acme.ru\n", "app token: yes\n",
		"home: answers, 12 ms\n", "connection: direct\n", "online: 1m30s\n", "exit: home\n", "dns check: bypass\n",
		"doh policy: not checked\n", "log (last 2 lines):\na\nb\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in\n%s", want, got)
		}
	}
	if got := (Diag{HomeMs: -1, DNS: "skipped"}).Text(now); !strings.Contains(got, "dns check: skipped (no exit)\n") {
		t.Errorf("skipped:\n%s", got)
	}
	empty := Diag{HomeMs: -1}.Text(now)
	for _, want := range []string{"service: not responding\n", "home: not measured\n", "email: unknown\n", "login: none\n"} {
		if !strings.Contains(empty, want) {
			t.Errorf("no %q in\n%s", want, empty)
		}
	}
	if strings.Contains(empty, "online:") || strings.Contains(empty, "log (") || strings.Contains(empty, "connection:") {
		t.Errorf("extra lines:\n%s", empty)
	}
}

func TestTextCap(t *testing.T) {
	var lines []string
	for i := 0; i < 50; i++ {
		lines = append(lines, fmt.Sprintf("%02d ", i)+strings.Repeat("ж", 500))
	}
	got := Diag{HomeMs: -1, Log: lines}.Text(time.Time{})
	if n := utf8.RuneCountInString(got); n > MaxText {
		t.Fatalf("runes %d", n)
	}
	if !strings.Contains(got, "49 ") || strings.Contains(got, "\n00 ") || strings.Contains(got, "(last 50 lines)") {
		t.Errorf("старые строки не отброшены")
	}
}

func TestTail(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "app.log")
	var b strings.Builder
	for i := 0; i < 3000; i++ {
		b.WriteString("line ")
		b.WriteString(strings.Repeat("x", i%50))
		b.WriteString(" relay 203.0.113.9\r\n")
	}
	b.WriteString("last jetbox://connect#k=3F2504E0-4F89-41D3-9A0C-0305E82C3301 mgmt.example\n")
	if err := os.WriteFile(p, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	got := Tail(p, LogLines, "mgmt.example")
	if len(got) != LogLines {
		t.Fatalf("lines = %d", len(got))
	}
	if !strings.HasPrefix(got[LogLines-1], "last jetbox://connect#<…> <management>") {
		t.Errorf("last = %q", got[LogLines-1])
	}
	for _, l := range got {
		if strings.Contains(l, "203.0.113") || strings.Contains(l, "\r") || strings.Contains(l, "3F2504E0") {
			t.Errorf("not filtered: %q", l)
		}
	}
	if Tail(filepath.Join(dir, "none"), 5) != nil {
		t.Error("missing file")
	}
}

func TestMailto(t *testing.T) {
	u := Mailto("help@jet-net.net", "JetBox: Windows 1.0.8 (18)", "нет интернета", "app: x\nlog:\na b\n")
	pu, err := url.Parse(u)
	if err != nil || pu.Scheme != "mailto" || pu.Opaque != "help@jet-net.net" {
		t.Fatalf("%q %v", u, err)
	}
	if strings.Contains(u, "+") {
		t.Errorf("space as +: %q", u)
	}
	q := pu.Query()
	if q.Get("subject") != "JetBox: Windows 1.0.8 (18)" || q.Get("body") != "нет интернета\n\n---\napp: x\nlog:\na b\n" {
		t.Errorf("query %v", q)
	}

	var lines []string
	for i := 0; i < 50; i++ {
		lines = append(lines, fmt.Sprintf("line %02d with some text here", i))
	}
	u = Mailto("help@jet-net.net", "s", "msg", Diag{HomeMs: -1, Log: lines}.Text(time.Time{}))
	if len(u) > MaxMailto {
		t.Errorf("len %d", len(u))
	}
	u2 := Mailto("help@jet-net.net", "s", strings.Repeat("я", 3000), "app: x\n")
	if len(u2) > MaxMailto || !strings.Contains(u2, "%D1%8F") {
		t.Errorf("long message: len %d", len(u2))
	}
	body, _ := url.Parse(u)
	b := body.Query().Get("body")
	if !strings.HasPrefix(b, "msg\n\n---\napp: JetBox") || !strings.HasSuffix(b, "line 49 with some text here\n") ||
		strings.Contains(b, "line 00") || strings.Contains(b, "(last 50 lines)") {
		t.Errorf("body %q", b)
	}
}
