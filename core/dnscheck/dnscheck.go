// Package dnscheck — «DNS идёт мимо JetBox»: проба канарейкой (спека VPN_Box
// 2026-11-28-app-help-and-dns-check-design.md §3).
//
// Коробка отвечает на имя-канарейку своим адресом-меткой A 192.0.2.53 (TEST-NET-1); публичной
// записи нет, любой другой резолвер ответит NXDOMAIN или чем-то иным. Два запроса:
//
//	(а) прямо в DNS текущего дома через туннель: метка — коробка канарейку знает; иначе
//	    коробка старая — проверку не делаем (без ложной тревоги);
//	(б) системным резолвером, как браузер: метка — DNS идёт через коробку; другой ответ или
//	    NXDOMAIN — мимо; нет ответа — неизвестно.
//
// Против кэша DNS ОС (он держит и NXDOMAIN) сначала спрашивается случайное имя
// <nonce>.<канарейка>; если коробка такое не знает (канарейка без подимён), — точное имя.
// DoH браузера проба не видит: браузер резолвит сам.
package dnscheck

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net"
	"net/netip"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

// Name — имя-канарейка рынка RU (у другого рынка — своё имя).
const Name = "dnscheck.jet-net.net"

// Marker — адрес-метка коробки.
var Marker = netip.MustParseAddr("192.0.2.53")

// Result — исход проверки; строка уходит в окно и в диагностику.
type Result string

const (
	Unknown  Result = ""          // не проверяли (не «Под защитой»)
	OldBox   Result = "old-box"   // коробка канарейку не знает — ничего не показываем
	Ok       Result = "ok"        // системный DNS идёт через коробку
	Bypass   Result = "bypass"    // системный DNS идёт мимо коробки — капсула
	NoAnswer Result = "no-answer" // системный резолвер не ответил — ничего не показываем
)

// Timeout — потолок одного запроса.
const Timeout = 3 * time.Second

// Checker — проверка; поля подменяются в тестах.
type Checker struct {
	Name string // пусто — Name
	// Direct — A-запрос прямо на addr ("ip:53"); пусто — нет адреса в ответе.
	Direct func(ctx context.Context, addr, name string) ([]netip.Addr, error)
	// System — A-запрос системным резолвером; NXDOMAIN — errNotFound (IsNotFound).
	System func(ctx context.Context, name string) ([]netip.Addr, error)
	Nonce  func() string
}

// New — проверка с настоящими запросами.
func New() *Checker {
	return &Checker{Name: Name, Direct: QueryA, System: systemA, Nonce: nonce}
}

// Check — исход для дома с DNS по адресу box ("ip:53", как homeprobe.AddrFor).
func (c *Checker) Check(ctx context.Context, box string) Result {
	base := c.Name
	if base == "" {
		base = Name
	}
	name := ""
	for _, n := range []string{c.Nonce() + "." + base, base} {
		qctx, cancel := context.WithTimeout(ctx, Timeout)
		ips, err := c.Direct(qctx, box, n)
		cancel()
		if err == nil && has(ips, Marker) {
			name = n
			break
		}
		if ctx.Err() != nil {
			return Unknown
		}
	}
	if name == "" {
		return OldBox
	}
	// «Мимо» — только если системный резолвер дважды подряд ответил не меткой: getaddrinfo
	// macOS отдаёт «нет такого имени» (EAI_NONAME) и на мгновенный SERVFAIL пересылки.
	res := Unknown
	for try := 0; try < 2; try++ {
		if try > 0 && name != base {
			name = c.Nonce() + "." + base // свежее имя — мимо кэша отрицательного ответа
		}
		qctx, cancel := context.WithTimeout(ctx, Timeout)
		ips, err := c.System(qctx, name)
		cancel()
		switch {
		case err == nil && has(ips, Marker):
			return Ok
		case err == nil, IsNotFound(err):
			res = Bypass
			continue
		case ctx.Err() != nil:
			return Unknown
		}
		return NoAnswer
	}
	return res
}

func has(ips []netip.Addr, want netip.Addr) bool {
	for _, ip := range ips {
		if ip.Unmap() == want {
			return true
		}
	}
	return false
}

func nonce() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return "n" + hex.EncodeToString(b[:])
}

// IsNotFound — резолвер ответил «такого имени нет» (NXDOMAIN или пустой ответ).
func IsNotFound(err error) bool {
	var de *net.DNSError
	return errors.As(err, &de) && de.IsNotFound
}

// systemA — системный резолвер ОС: на Windows без cgo — GetAddrInfoW (учитывает NRPT), на macOS —
// libc (учитывает резолверы по доменам, DNS-профили). Его же кэш DNS — потому и nonce.
func systemA(ctx context.Context, name string) ([]netip.Addr, error) {
	return net.DefaultResolver.LookupNetIP(ctx, "ip4", name)
}

// QueryA — один A-запрос с рекурсией по UDP прямо на addr; ответ — адреса A из ответа.
// NXDOMAIN — *net.DNSError с IsNotFound.
func QueryA(ctx context.Context, addr, name string) ([]netip.Addr, error) {
	qn, err := dnsmessage.NewName(name + ".")
	if err != nil {
		return nil, err
	}
	var idb [2]byte
	_, _ = rand.Read(idb[:])
	id := uint16(idb[0])<<8 | uint16(idb[1])
	msg := dnsmessage.Message{
		Header:    dnsmessage.Header{ID: id, RecursionDesired: true},
		Questions: []dnsmessage.Question{{Name: qn, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET}},
	}
	q, err := msg.Pack()
	if err != nil {
		return nil, err
	}
	var d net.Dialer
	conn, err := d.DialContext(ctx, "udp", addr)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(Timeout)
	}
	_ = conn.SetDeadline(deadline)
	stop := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Now()) })
	defer stop()
	if _, err := conn.Write(q); err != nil {
		return nil, ctxErrOr(ctx, err)
	}
	buf := make([]byte, 1500)
	for {
		n, err := conn.Read(buf)
		if err != nil {
			return nil, ctxErrOr(ctx, err)
		}
		var p dnsmessage.Parser
		h, err := p.Start(buf[:n])
		if err != nil || h.ID != id || !h.Response {
			continue // чужой или битый пакет — ждём свой
		}
		if h.RCode == dnsmessage.RCodeNameError {
			return nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
		}
		if h.RCode != dnsmessage.RCodeSuccess {
			return nil, &net.DNSError{Err: h.RCode.String(), Name: name}
		}
		if err := p.SkipAllQuestions(); err != nil {
			return nil, err
		}
		var out []netip.Addr
		for {
			ah, err := p.AnswerHeader()
			if errors.Is(err, dnsmessage.ErrSectionDone) {
				return out, nil
			}
			if err != nil {
				return out, err
			}
			if ah.Type != dnsmessage.TypeA {
				if err := p.SkipAnswer(); err != nil {
					return out, err
				}
				continue
			}
			a, err := p.AResource()
			if err != nil {
				return out, err
			}
			out = append(out, netip.AddrFrom4(a.A))
		}
	}
}

// ctxErrOr — ошибка контекста, если чтение прервал его срок или отмена. Срок сокета равен сроку
// контекста и может сработать на миг раньше, чем ctx.Err() — тогда тоже DeadlineExceeded.
func ctxErrOr(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var ne net.Error
	if d, ok := ctx.Deadline(); ok && errors.As(err, &ne) && ne.Timeout() && !time.Now().Before(d.Add(-50*time.Millisecond)) {
		return context.DeadlineExceeded
	}
	return err
}
