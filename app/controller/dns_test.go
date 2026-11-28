package controller

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/netbirdio/netbird/client/proto"

	"github.com/dsm150/jetbox-desktop/core/exitpick"
	"github.com/dsm150/jetbox-desktop/core/flow"
)

type fakeDNS struct {
	mu    sync.Mutex
	res   string
	calls []string
}

func (f *fakeDNS) check(_ context.Context, ip string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, ip)
	return f.res
}

func (f *fakeDNS) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func TestDNSCheckWhenProtected(t *testing.T) {
	dns := &fakeDNS{res: "bypass"}
	clk := &clock{t: time.Unix(1793000000, 0)}
	s := &fakeStatus{st: &proto.StatusResponse{Status: "Idle"}}
	e := &fakeEngine{box: flow.Box{Name: "Demo", ExitNode: "sv-demo-exit"}, hasBox: true}
	c, _ := newCtlOpts(e, s, Options{DNSCheck: dns.check, Now: clk.Now})
	c.Init(context.Background())
	if dns.count() != 0 || c.State().Panel.DNS != "" {
		t.Fatal("проверка без защиты")
	}

	s.set(connected())
	c.Refresh(context.Background())
	waitFor(t, "капсула", func() bool { return c.State().Panel.DNS == "bypass" })
	if dns.calls[0] != "100.64.239.180" {
		t.Fatalf("адрес %v", dns.calls)
	}
	// Следующие опросы держат исход и не проверяют заново до dnsEvery.
	clk.t = clk.t.Add(time.Minute)
	c.Refresh(context.Background())
	if c.State().Panel.DNS != "bypass" || dns.count() != 1 {
		t.Fatalf("повтор: %d %q", dns.count(), c.State().Panel.DNS)
	}
	dns.mu.Lock()
	dns.res = "ok"
	dns.mu.Unlock()
	clk.t = clk.t.Add(dnsEvery)
	c.Refresh(context.Background())
	waitFor(t, "ok", func() bool { return c.State().Panel.DNS == "ok" })

	// Защита снята — исход забыт; снова «Под защитой» — проверка сразу.
	s.set(&proto.StatusResponse{Status: "Idle"})
	c.Refresh(context.Background())
	if c.State().Panel.DNS != "" {
		t.Fatal("исход без защиты")
	}
	s.set(connected())
	c.Refresh(context.Background())
	waitFor(t, "третья проверка", func() bool { return dns.count() == 3 })
}

func TestDNSCheckOnHelpOpen(t *testing.T) {
	dns := &fakeDNS{res: "ok"}
	e := &fakeEngine{box: flow.Box{Name: "Demo", ExitNode: "sv-demo-exit"}, hasBox: true}
	c, _ := newCtlOpts(e, &fakeStatus{st: connected()}, Options{DNSCheck: dns.check,
		Help: HelpOptions{Diagnostics: func(s State) string { return "dns check: " + s.Panel.DNS }}})
	c.Init(context.Background())
	waitFor(t, "первая", func() bool { return c.State().Panel.DNS == "ok" })
	dns.mu.Lock()
	dns.res = "bypass"
	dns.mu.Unlock()
	c.OpenHelp(context.Background())
	if st := c.State(); st.Panel.DNS != "bypass" || st.Help.Diagnostics != "dns check: bypass" {
		t.Fatalf("%q %q", st.Panel.DNS, st.Help.Diagnostics)
	}
}

// Офис → дом: туннель остался Connected, локальная сеть сменилась — капсула прячется сразу, через
// netSettle — проверка вне очереди.
func TestDNSRecheckOnNetworkChange(t *testing.T) {
	dns := &fakeDNS{res: "bypass"}
	clk := &clock{t: time.Unix(1793000000, 0)}
	var mu sync.Mutex
	net := "Wi-Fi=192.168.1.23"
	e := &fakeEngine{box: flow.Box{Name: "Demo", ExitNode: "sv-demo-exit"}, hasBox: true}
	c, _ := newCtlOpts(e, &fakeStatus{st: connected()}, Options{DNSCheck: dns.check, Now: clk.Now,
		Network: func() string { mu.Lock(); defer mu.Unlock(); return net }})
	c.Init(context.Background())
	waitFor(t, "капсула", func() bool { return c.State().Panel.DNS == "bypass" })

	clk.t = clk.t.Add(time.Minute)
	c.Refresh(context.Background())
	if dns.count() != 1 {
		t.Fatal("проверка без смены сети")
	}
	mu.Lock()
	net = "Wi-Fi=10.0.0.7"
	mu.Unlock()
	dns.mu.Lock()
	dns.res = "ok"
	dns.mu.Unlock()
	c.Refresh(context.Background())
	if st := c.State(); st.Panel.DNS != "" || dns.count() != 1 {
		t.Fatalf("сразу после смены: %q %d", st.Panel.DNS, dns.count())
	}
	// Следующий опрос до netSettle — проверки ещё нет (живьём 28.11 она шла сразу: сброс dnsAt
	// обходил ожидание).
	clk.t = clk.t.Add(3 * time.Second)
	c.Refresh(context.Background())
	time.Sleep(50 * time.Millisecond)
	if dns.count() != 1 {
		t.Fatalf("проверка до netSettle: %d", dns.count())
	}
	clk.t = clk.t.Add(netSettle)
	c.Refresh(context.Background())
	waitFor(t, "перепроверка", func() bool { return c.State().Panel.DNS == "ok" })
	if dns.count() != 2 {
		t.Fatalf("проверок %d", dns.count())
	}
	clk.t = clk.t.Add(time.Minute)
	c.Refresh(context.Background())
	if dns.count() != 2 {
		t.Fatal("лишняя проверка")
	}
}

// Без выхода (x=0, «Без выхода») DNS не проверяется, капсулы нет, в панели — skipped.
func TestDNSSkippedWithoutExit(t *testing.T) {
	dns := &fakeDNS{res: "bypass"}
	e := &fakeEngine{box: flow.Box{Name: "Demo", NoExit: true}, hasBox: true}
	s := &fakeStatus{st: connected()}
	s.setNets([]exitpick.Network{{ID: "lan", Range: "10.0.0.0/24", Selected: true}})
	c, _ := newCtlOpts(e, s, Options{DNSCheck: dns.check})
	c.Init(context.Background())
	c.OpenHelp(context.Background())
	time.Sleep(50 * time.Millisecond)
	st := c.State()
	if !st.Panel.Connected || st.Panel.DNS != DNSSkipped || dns.count() != 0 {
		t.Fatalf("connected=%v dns=%q checks=%d", st.Panel.Connected, st.Panel.DNS, dns.count())
	}
}
