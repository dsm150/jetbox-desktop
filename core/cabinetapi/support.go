package cabinetapi

import (
	"context"
	"net/http"
	"unicode/utf8"
)

// Пределы полей support (§3а спеки «Помощь»): длиннее — 413 too_long.
const (
	MaxSupportMessage     = 4000
	MaxSupportDiagnostics = 16000
)

// SupportRequest — сообщение в чат поддержки Кабинета. Diagnostics — уже отфильтрованная
// диагностика (core/support) или пусто.
type SupportRequest struct {
	Message     string
	Diagnostics string
	Version     string // «1.0.8 (18)»
}

// SupportReply — удачный support: обещание срока ответа на языке Lang (может быть пустым) и
// адрес поддержки рынка (support_email; пусто — не прислан).
type SupportReply struct {
	Promise      string
	SupportEmail string
}

// Support — «Помощь»: сообщение ложится в тред поддержки клиента в Кабинете. Поля длиннее
// пределов обрезаются здесь же. support_email Кабинет кладёт в любой ответ: у удачного — в
// SupportReply, у отказа — в Error.Support. KindUnauthorized — токен неизвестен (приложение
// уходит в письмо); KindTooMany — RetryAfter; KindTooLong — 413.
func (c *Client) Support(ctx context.Context, token string, req SupportRequest) (SupportReply, error) {
	r, err := c.post(ctx, "support", map[string]string{
		"message":     Clip(req.Message, MaxSupportMessage),
		"diagnostics": Clip(req.Diagnostics, MaxSupportDiagnostics),
		"platform":    c.Platform,
		"version":     req.Version,
		"lang":        c.lang(),
	}, token)
	if err != nil {
		return SupportReply{}, err
	}
	email := r.str("support_email")
	fail := func(k Kind) error {
		return &Error{Kind: k, Status: r.status, AttemptsLeft: -1, Support: email}
	}
	switch {
	case r.status == http.StatusOK:
		if ok, _ := r.body["ok"].(bool); !ok {
			return SupportReply{}, fail(KindUnexpected)
		}
		return SupportReply{Promise: r.str("promise"), SupportEmail: email}, nil
	case r.status == http.StatusUnauthorized:
		return SupportReply{}, fail(KindUnauthorized)
	case r.status == http.StatusRequestEntityTooLarge:
		return SupportReply{}, fail(KindTooLong)
	case r.status == http.StatusTooManyRequests:
		e := fail(KindTooMany).(*Error)
		if v, ok := r.body["retry_after"].(float64); ok && v > 0 {
			e.RetryAfter = int(v)
		}
		return SupportReply{}, e
	case r.status == http.StatusBadGateway:
		return SupportReply{}, fail(KindUnavailable)
	}
	return SupportReply{}, fail(KindUnexpected)
}

// Clip — не больше n символов (рун, как считает Кабинет — длина строки Python), по границе руны.
func Clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	i := 0
	for j := range s {
		if i == n {
			return s[:j]
		}
		i++
	}
	return s
}
