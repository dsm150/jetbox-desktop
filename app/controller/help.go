package controller

import (
	"context"
	"errors"
	"strings"

	"github.com/dsm150/jetbox-desktop/core/cabinetapi"
	"github.com/dsm150/jetbox-desktop/core/support"
)

// «Помощь» (спека VPN_Box 2026-11-28-app-help-and-dns-check-design.md §2): есть токен входа по
// почте — сообщение в чат поддержки Кабинета (POST support); токена нет, токен не принят или
// Кабинет не ответил — письмо на адрес поддержки с диагностикой в теле.

// Ошибки экрана «Напишите нам» (HelpState.Error).
const (
	HelpErrRateLimited = "rate-limited" // 429: повторить не раньше RetryAt
	HelpErrTooLong     = "too-long"     // 413
	HelpErrEmpty       = "empty"        // ни текста, ни диагностики
)

// SupportAddress — адрес поддержки по умолчанию, пока Кабинет не прислал свой (support_email
// в ответах support): у будущих рынков адрес не зашит в приложение.
const SupportAddress = "help@jet-net.net"

// ValidSupportAddress — адрес поддержки годится для mailto: одна почта без пробелов, двоеточий и
// параметров (поле приходит из сети).
func ValidSupportAddress(addr string) bool {
	return addr != "" && ValidEmail(addr) && !strings.ContainsAny(addr, ":?&#/\\<>\"' ")
}

// supportAddress — адрес для письма: запомненный из ответа Кабинета или SupportAddress.
func (c *Controller) supportAddress() string {
	if a := strings.TrimSpace(c.supportEmail.Load()); ValidSupportAddress(a) {
		return a
	}
	return SupportAddress
}

// rememberSupport — support_email из ответа Кабинета (любого, и 401/429): запомнить.
func (c *Controller) rememberSupport(addr string) {
	addr = strings.TrimSpace(addr)
	if !ValidSupportAddress(addr) || addr == c.supportEmail.Load() {
		return
	}
	if err := c.supportEmail.Save(addr); err != nil {
		c.logf("помощь: адрес поддержки не сохранён: %v", err)
	}
}

// HelpState — экран «Напишите нам». Окно рисует его поверх текущего экрана, пока Open.
type HelpState struct {
	Open    bool   `json:"open"`
	Sending bool   `json:"sending"`
	Sent    bool   `json:"sent"`    // ушло в Кабинет
	Promise string `json:"promise"` // обещание срока ответа от Кабинета; пусто — текст по умолчанию
	// Mail — ушли в письмо: открыли почтовую программу (MailFailed — не открылась).
	Mail       bool   `json:"mail"`
	MailFailed bool   `json:"mailFailed"`
	Address    string `json:"address"` // адрес поддержки для письма и подсказки
	Error      string `json:"error"`   // HelpErr*; пусто — нет
	RetryAt    int64  `json:"retryAt"` // unix-секунды для HelpErrRateLimited; 0 — Кабинет не сказал
	// Diagnostics — ровно тот текст, что уйдёт («Что входит в диагностику»).
	Diagnostics string `json:"diagnostics"`
}

// HelpOptions — зависимости «Помощи» от приложения.
type HelpOptions struct {
	// Diagnostics — текст диагностики по состоянию (support.Diag.Text с журналом); nil — пусто.
	Diagnostics func(s State) string
	// Subject — тема письма: «JetBox: Windows 1.0.8 (18)».
	Subject string
	// Version — версия для Кабинета: «1.0.8 (18)».
	Version string
	// OpenMail — открыть ссылку mailto почтовой программой; nil — не открывать (MailFailed).
	OpenMail func(url string) error
}

// OpenHelp — пункт «Помощь» в трее и в «Настройках»: экран «Напишите нам» с превью диагностики.
// Сразу же — свежая проверка DNS, чтобы в диагностике был её исход.
func (c *Controller) OpenHelp(ctx context.Context) {
	addr := c.supportAddress()
	c.update(func(s *State) {
		if !s.Help.Sending {
			s.Help = HelpState{Open: true, Address: addr}
		}
		s.Help.Open = true
	})
	c.refreshHelpPreview()
	c.checkDNSNow(ctx) // исход в превью кладёт runDNS
}

// CloseHelp — «Назад» / «Готово».
func (c *Controller) CloseHelp() {
	c.mutate(func(s *State) bool {
		if !s.Help.Open || s.Help.Sending {
			return false
		}
		s.Help = HelpState{}
		return true
	})
}

// refreshHelpPreview — превью диагностики заново, пока человек пишет; после «Отправить» превью
// не трогаем: оно и есть отправленное.
func (c *Controller) refreshHelpPreview() {
	if !c.State().Help.editing() {
		return
	}
	text := c.diagnostics()
	c.mutate(func(s *State) bool {
		if !s.Help.editing() {
			return false
		}
		s.Help.Diagnostics = text
		return true
	})
}

// editing — экран «Напишите нам» открыт и ещё ничего не отправлено.
func (h HelpState) editing() bool { return h.Open && !h.Sending && !h.Sent && !h.Mail }

func (c *Controller) diagnostics() string {
	if c.help.Diagnostics == nil {
		return ""
	}
	return c.help.Diagnostics(c.State())
}

// SendHelp — «Отправить».
func (c *Controller) SendHelp(ctx context.Context, message string, attach bool) {
	message = strings.TrimSpace(message)
	// Уходит ровно то, что показано в «Что входит в диагностику» (§2.1); превью нет — собрать.
	diag := ""
	if attach {
		diag = c.State().Help.Diagnostics
		if diag == "" {
			diag = c.diagnostics()
		}
	}
	if !c.mutate(func(s *State) bool {
		if !s.Help.Open || s.Help.Sending {
			return false
		}
		if message == "" {
			s.Help.Error = HelpErrEmpty
			return true
		}
		s.Help.Sending, s.Help.Error, s.Help.RetryAt = true, "", 0
		if attach {
			s.Help.Diagnostics = diag
		}
		return true
	}) || message == "" {
		return
	}

	token, ok, err := c.tokens.Load()
	if err != nil {
		c.logf("помощь: токен не прочитать: %v — письмом", err)
	}
	if ok && c.cabinet != nil {
		reply, err := c.cabinet.Support(ctx, token, cabinetapi.SupportRequest{
			Message: message, Diagnostics: diag, Version: c.help.Version,
		})
		c.logf("помощь: Кабинет: %v", errOrOK(err))
		var ce *cabinetapi.Error
		if errors.As(err, &ce) {
			c.rememberSupport(ce.Support)
		} else if err == nil {
			c.rememberSupport(reply.SupportEmail)
		}
		switch {
		case err == nil:
			c.update(func(s *State) {
				s.Help.Sending, s.Help.Sent, s.Help.Promise = false, true, reply.Promise
				s.Help.Address = c.supportAddress()
			})
			return
		case errors.As(err, &ce) && ce.Kind == cabinetapi.KindTooMany:
			at := int64(0)
			if ce.RetryAfter > 0 {
				at = c.now().Unix() + int64(ce.RetryAfter)
			}
			c.update(func(s *State) {
				s.Help.Sending, s.Help.Error, s.Help.RetryAt = false, HelpErrRateLimited, at
			})
			return
		case errors.As(err, &ce) && ce.Kind == cabinetapi.KindTooLong:
			c.update(func(s *State) { s.Help.Sending, s.Help.Error = false, HelpErrTooLong })
			return
		}
		// 401, 502, сеть, прочее — письмом.
	}
	addr := c.supportAddress()
	c.logf("помощь: письмом (токен %v, диагностика %v)", ok, attach)
	url := support.Mailto(addr, c.help.Subject, message, diag)
	failed := c.help.OpenMail == nil
	if !failed {
		if err := c.help.OpenMail(url); err != nil {
			c.logf("помощь: почтовая программа не открылась: %v", err)
			failed = true
		}
	}
	c.update(func(s *State) {
		s.Help.Sending, s.Help.Mail, s.Help.MailFailed, s.Help.Address = false, true, failed, addr
	})
}

func errOrOK(err error) any {
	if err == nil {
		return "ok"
	}
	return err
}
