package controller

import (
	"context"
	"time"
)

// Проверка «DNS идёт мимо JetBox» (core/dnscheck): только при «Под защитой» — при входе в него,
// при смене дома, при смене локальной сети (офис → дом: туннель может остаться Connected), раз в
// dnsEvery и при открытии «Помощи». Проверка идёт в своей горутине: три
// запроса по 3 с не должны держать опрос панели.

// dnsEvery — как часто повторять проверку при «Под защитой».
const dnsEvery = 10 * time.Minute

// dnsTimeout — потолок одной проверки (два-три запроса по 3 с).
const dnsTimeout = 10 * time.Second

// netSettle — сколько ждать после смены локальной сети: служба успевает перенастроить DNS.
const netSettle = 5 * time.Second

// noteNetwork — отпечаток локальной сети по опросу панели; сменился — прежний исход проверки
// уже не про эту сеть: капсула прячется до перепроверки через netSettle. Под c.mu.
func (c *Controller) noteNetworkLocked(fp string) {
	if fp == c.netFP {
		return
	}
	if c.netFP != "" || c.netSeen {
		c.netChangedAt = c.now()
		c.dnsResult, c.dnsAt = "", time.Time{}
	}
	c.netFP, c.netSeen = fp, true
}

// DNSSkipped — исход для панели и диагностики в режиме без выхода: человек сам выбрал не пускать
// интернет через коробку — проверять и предупреждать не о чем (решение руководителя 28.11).
const DNSSkipped = "skipped"

// withoutExit — режим без выхода: служба без выхода или в коробке запомнено «Без выхода» (x=0).
func withoutExit(s *State) bool { return s.Panel.NoExit || s.NoExit }

// DNSCheckFunc — проверка для дома с адресом пира boxIP; ответ — dnscheck.Result.
type DNSCheckFunc func(ctx context.Context, boxIP string) string

// dnsShownLocked — исход для панели: только для текущего дома и при «Под защитой». Под c.mu.
func (c *Controller) dnsShownLocked(connected bool, boxIP string) string {
	if !connected || boxIP == "" {
		c.dnsResult, c.dnsIP, c.dnsAt = "", "", time.Time{}
		return ""
	}
	if c.dnsIP != boxIP {
		return ""
	}
	return c.dnsResult
}

// dnsDue — пора проверять (и помечает проверку начатой). Под c.mu не вызывать.
func (c *Controller) dnsDue(connected bool, boxIP string, force bool) bool {
	if c.dnsCheck == nil || !connected || boxIP == "" {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.dnsRunning {
		return false
	}
	// Сеть сменилась недавно — ждём netSettle (служба перенастраивает DNS); проверку вне
	// очереди запустит maybeCheckDNS с force.
	if !force && !c.netChangedAt.IsZero() {
		return false
	}
	if !force && c.dnsIP == boxIP && !c.dnsAt.IsZero() && c.now().Sub(c.dnsAt) < dnsEvery {
		return false
	}
	c.dnsRunning = true
	return true
}

// runDNS — одна проверка и её исход в панель.
func (c *Controller) runDNS(ctx context.Context, boxIP string) {
	ctx, cancel := context.WithTimeout(ctx, dnsTimeout)
	res := c.dnsCheck(ctx, boxIP)
	cancel()
	defer c.refreshHelpPreview() // исход проверки — и в превью диагностики «Помощи»
	c.mutate(func(s *State) bool {
		c.dnsRunning = false
		if !s.Panel.Connected || withoutExit(s) || c.panelIP != boxIP {
			return false // пока проверяли, защита снята, выход выключен или дом сменился
		}
		if res != c.dnsResult || c.dnsIP != boxIP {
			c.logf("dns: проверка канарейкой: %q", res)
		}
		c.dnsResult, c.dnsIP, c.dnsAt = res, boxIP, c.now()
		if s.Panel.DNS == res {
			return false
		}
		s.Panel.DNS = res
		return true
	})
}

// maybeCheckDNS — после опроса панели: пора — проверка в фоне. Сеть сменилась netSettle назад —
// проверка вне очереди.
func (c *Controller) maybeCheckDNS(connected bool, boxIP string) {
	c.mu.Lock()
	settled := !c.netChangedAt.IsZero() && c.now().Sub(c.netChangedAt) >= netSettle
	c.mu.Unlock()
	if c.dnsDue(connected, boxIP, settled) {
		if settled {
			c.mu.Lock()
			c.netChangedAt = time.Time{}
			c.mu.Unlock()
		}
		go c.runDNS(context.Background(), boxIP)
	}
}

// checkDNSNow — проверка сейчас («Помощь»); false — не «Под защитой» или проверка уже идёт.
func (c *Controller) checkDNSNow(ctx context.Context) bool {
	c.mu.Lock()
	connected, ip := c.st.Panel.Connected && !withoutExit(&c.st), c.panelIP
	c.mu.Unlock()
	if !c.dnsDue(connected, ip, true) {
		return false
	}
	c.runDNS(ctx, ip)
	return true
}
