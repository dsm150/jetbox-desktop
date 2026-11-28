package dnscheck

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"testing"

	"golang.org/x/net/dns/dnsmessage"
)

var (
	other = netip.MustParseAddr("203.0.113.7")
	nx    = &net.DNSError{Err: "no such host", IsNotFound: true}
	tout  = &net.DNSError{Err: "timeout", IsTimeout: true}
)

type answer struct {
	ips []netip.Addr
	err error
}

func checker(direct, system map[string]answer, asked *[]string) *Checker {
	look := func(m map[string]answer, kind, name string) ([]netip.Addr, error) {
		if asked != nil {
			*asked = append(*asked, kind+" "+name)
		}
		a, ok := m[name]
		if !ok {
			return nil, nx
		}
		return a.ips, a.err
	}
	return &Checker{
		Name:   "c.test",
		Direct: func(_ context.Context, addr, name string) ([]netip.Addr, error) { return look(direct, "direct", name) },
		System: func(_ context.Context, name string) ([]netip.Addr, error) { return look(system, "system", name) },
		Nonce:  func() string { return "n1" },
	}
}

func TestCheck(t *testing.T) {
	mark := []netip.Addr{Marker}
	both := map[string]answer{"n1.c.test": {ips: mark}, "c.test": {ips: mark}}
	exactOnly := map[string]answer{"c.test": {ips: mark}}
	cases := []struct {
		name           string
		direct, system map[string]answer
		want           Result
	}{
		{"через коробку", both, map[string]answer{"n1.c.test": {ips: mark}}, Ok},
		{"мимо: NXDOMAIN", both, nil, Bypass},
		{"мимо: чужой адрес", both, map[string]answer{"n1.c.test": {ips: []netip.Addr{other}}}, Bypass},
		{"мимо: пустой ответ", both, map[string]answer{"n1.c.test": {}}, Bypass},
		{"системный не ответил", both, map[string]answer{"n1.c.test": {err: tout}}, NoAnswer},
		{"старая коробка: NXDOMAIN", nil, nil, OldBox},
		{"старая коробка: молчит", map[string]answer{"n1.c.test": {err: tout}, "c.test": {err: tout}}, nil, OldBox},
		{"старая коробка: другой адрес", map[string]answer{"c.test": {ips: []netip.Addr{other}}}, nil, OldBox},
		{"канарейка без подимён: точное имя", exactOnly, map[string]answer{"c.test": {ips: mark}}, Ok},
		{"канарейка без подимён: мимо", exactOnly, map[string]answer{"n1.c.test": {ips: mark}}, Bypass},
	}
	for _, tc := range cases {
		if got := checker(tc.direct, tc.system, nil).Check(context.Background(), "100.64.0.1:53"); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

// macOS: мгновенный «нет имени» при сбое пересылки — второй запрос со свежим именем прошёл.
func TestCheckBypassNeedsTwo(t *testing.T) {
	mark := []netip.Addr{Marker}
	n := 0
	c := checker(nil, nil, nil)
	c.Direct = func(context.Context, string, string) ([]netip.Addr, error) { return mark, nil }
	c.Nonce = func() string { n++; return "n" + string(rune('0'+n)) }
	var asked []string
	c.System = func(_ context.Context, name string) ([]netip.Addr, error) {
		asked = append(asked, name)
		if len(asked) == 1 {
			return nil, nx
		}
		return mark, nil
	}
	if got := c.Check(context.Background(), "x:53"); got != Ok {
		t.Fatalf("%q", got)
	}
	if len(asked) != 2 || asked[0] == asked[1] {
		t.Fatalf("имена %v", asked)
	}
}

func TestCheckCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c := checker(nil, nil, nil)
	c.Direct = func(ctx context.Context, _, _ string) ([]netip.Addr, error) { return nil, ctx.Err() }
	if got := c.Check(ctx, "x:53"); got != Unknown {
		t.Errorf("canceled: %q", got)
	}
}

func TestIsNotFound(t *testing.T) {
	if !IsNotFound(nx) || IsNotFound(tout) || IsNotFound(errors.New("x")) || IsNotFound(nil) {
		t.Error("IsNotFound")
	}
}

// dnsServer — UDP-сервер на 127.0.0.1: отвечает reply(вопрос) — пакетом или ничего.
func dnsServer(t *testing.T, reply func(q dnsmessage.Message) *dnsmessage.Message) string {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pc.Close() })
	go func() {
		buf := make([]byte, 1500)
		for {
			n, from, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			var q dnsmessage.Message
			if q.Unpack(buf[:n]) != nil {
				continue
			}
			// Сначала чужой пакет — клиент должен его пропустить.
			junk := dnsmessage.Message{Header: dnsmessage.Header{ID: q.ID + 1, Response: true}}
			if b, err := junk.Pack(); err == nil {
				_, _ = pc.WriteTo(b, from)
			}
			if r := reply(q); r != nil {
				r.ID, r.Response, r.Questions = q.ID, true, q.Questions
				b, _ := r.Pack()
				_, _ = pc.WriteTo(b, from)
			}
		}
	}()
	return pc.LocalAddr().String()
}

func TestQueryA(t *testing.T) {
	addr := dnsServer(t, func(q dnsmessage.Message) *dnsmessage.Message {
		if q.Questions[0].Name.String() != "dnscheck.jet-net.net." || !q.RecursionDesired {
			return &dnsmessage.Message{Header: dnsmessage.Header{RCode: dnsmessage.RCodeNameError}}
		}
		h := dnsmessage.ResourceHeader{Name: q.Questions[0].Name, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET, TTL: 0}
		return &dnsmessage.Message{Answers: []dnsmessage.Resource{
			{Header: dnsmessage.ResourceHeader{Name: h.Name, Type: dnsmessage.TypeCNAME, Class: dnsmessage.ClassINET},
				Body: &dnsmessage.CNAMEResource{CNAME: h.Name}},
			{Header: h, Body: &dnsmessage.AResource{A: [4]byte{192, 0, 2, 53}}},
		}}
	})
	ips, err := QueryA(context.Background(), addr, "dnscheck.jet-net.net")
	if err != nil || len(ips) != 1 || ips[0] != Marker {
		t.Fatalf("QueryA = %v, %v", ips, err)
	}
	_, err = QueryA(context.Background(), addr, "other.example")
	if !IsNotFound(err) {
		t.Errorf("NXDOMAIN: %v", err)
	}
}

func TestQueryATimeout(t *testing.T) {
	addr := dnsServer(t, func(dnsmessage.Message) *dnsmessage.Message { return nil })
	ctx, cancel := context.WithTimeout(context.Background(), 200e6)
	defer cancel()
	if _, err := QueryA(ctx, addr, "dnscheck.jet-net.net"); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("timeout: %v", err)
	}
}
