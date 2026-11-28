// Package cabinetapi — API приложения в Кабинете JetBox: вход по рабочей почте с кодом,
// «Выйти» (отзыв устройства) и «Удалить аккаунт».
//
// Контракт — VPN_Box docs/product/06-cabinet.md, «2а. API приложения: вход по email» и таблица
// маршрутов `/api/app/v1/*`; эталон — AppLoginApi.kt Android 1.0.6:
//
//   - POST login/request {"email","lang","platform"} → 202 (ответ один для любого адреса);
//     422 bad_request; 429;
//   - POST login/verify {"email","code","device_name","platform"} → 200 {connect_url, app_token, …};
//     401 bad_code + attempts_left; 410 expired (reason: used — код уже использован);
//     409 device_limit | not_available; 422; 429; 502 unavailable;
//   - POST device/revoke, Bearer app_token, тело {} → 200 (и повтор погашенным токеном); 401 bad_token;
//     429; 502;
//   - POST account/delete, Bearer app_token, тело {} → 200; 401 unauthorized;
//     409 {"error":"last_owner","support":…}; 429; 502;
//   - POST support, Bearer app_token, {"message","diagnostics","platform","version","lang"} →
//     200 {"ok":true,"promise"}; 401 bad_token; 413 too_long; 429 rate_limited + retry_after
//     (спека VPN_Box 2026-11-28-app-help-and-dns-check-design.md §3а).
//
// Почта, код и токен — секреты для журнала: в тексты ошибок пакета не попадают (там только код
// ответа и вид сбоя сети). Пакет ничего не пишет в журнал сам.
//
// Запросы идут напрямую по TLS (системные корни), не через службу. Если туннель с выходом
// поднят, ОС поведёт их через выход — так же у Android.
package cabinetapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/dsm150/jetbox-desktop/core/jetboxlink"
)

// Kind — вид отказа Кабинета; по нему приложение выбирает текст.
type Kind int

const (
	KindNetwork      Kind = iota + 1 // сеть не дошла до Кабинета (нет интернета, таймаут, обрыв)
	KindBadRequest                   // 422 bad_request — Кабинет не принял адрес или код
	KindBadCode                      // 401 bad_code — неверный код (AttemptsLeft)
	KindExpired                      // 410 — код устарел или погашен
	KindUsed                         // 410 reason=used — код уже использован
	KindDeviceLimit                  // 409 device_limit — предел устройств
	KindNotAvailable                 // 409 not_available — подключение недоступно
	KindTooMany                      // 429 — лимит запросов
	KindUnavailable                  // 502 — management не ответил, повторить
	KindUnauthorized                 // 401 у запроса с токеном — токен неизвестен или погашен
	KindLastOwner                    // 409 last_owner — единственный владелец (Support)
	KindUnexpected                   // прочие коды и кривой ответ
	KindTooLong                      // 413 too_long — сообщение в поддержку длиннее предела
)

var kindNames = map[Kind]string{
	KindNetwork: "Network", KindBadRequest: "BadRequest", KindBadCode: "BadCode", KindExpired: "Expired",
	KindUsed: "Used", KindDeviceLimit: "DeviceLimit", KindNotAvailable: "NotAvailable", KindTooMany: "TooMany",
	KindUnavailable: "Unavailable", KindUnauthorized: "Unauthorized", KindLastOwner: "LastOwner",
	KindUnexpected: "Unexpected", KindTooLong: "TooLong",
}

func (k Kind) String() string {
	if s, ok := kindNames[k]; ok {
		return s
	}
	return fmt.Sprintf("Kind(%d)", int(k))
}

// Error — отказ запроса. Секретов в нём нет.
type Error struct {
	Kind   Kind
	Status int // код ответа; 0 — ответа не было
	// AttemptsLeft — остаток попыток у KindBadCode; -1 — Кабинет не сказал.
	AttemptsLeft int
	// Support — адрес поддержки из ответа 409 last_owner; пусто — не прислан.
	Support string
	// Net — вид сбоя сети (тип ошибки Go и таймаут), без адреса и тела.
	Net string
	// RetryAfter — секунды из 429 retry_after (support); 0 — Кабинет не сказал.
	RetryAfter int
}

func (e *Error) Error() string {
	if e.Status == 0 {
		return fmt.Sprintf("cabinet: %s (%s)", e.Kind, e.Net)
	}
	return fmt.Sprintf("cabinet: %s (HTTP %d)", e.Kind, e.Status)
}

// KindOf — вид отказа из цепочки; не *Error — KindUnexpected, nil — 0.
func KindOf(err error) Kind {
	if err == nil {
		return 0
	}
	var e *Error
	if errors.As(err, &e) {
		return e.Kind
	}
	return KindUnexpected
}

// Login — удачный verify. ConnectURL и AppToken — секреты (setup key и токен устройства).
type Login struct {
	ConnectURL string
	AppToken   string
}

// String — без секретов.
func (l Login) String() string { return "cabinetapi.Login{…}" }

// GoString — без секретов.
func (l Login) GoString() string { return l.String() }

// Client — клиент API приложения.
type Client struct {
	// BaseURL — база API со слэшем на конце; пусто — jetboxlink.AppAPIBase.
	BaseURL string
	// UserAgent — `JetBox-Windows/<версия>` или `JetBox-Mac/<версия>`, без почты.
	UserAgent string
	// Platform — `windows` или `macos` (поле platform запросов).
	Platform string
	// DeviceName — имя устройства для Кабинета, как у NetBird (platform.DeviceName), не имя компьютера.
	DeviceName string
	// Lang — язык писем; пусто — `ru`.
	Lang string
	// HTTP — свой клиент (тесты); nil — NewHTTPClient(), один на Client (свой Transport и
	// пул соединений на все вызовы).
	HTTP *http.Client

	once sync.Once
	hc   *http.Client
}

// Timeout — общий срок одного запроса (Android — 15 с на соединение и чтение).
const Timeout = 15 * time.Second

// maxBody — предел тела ответа.
const maxBody = 64 << 10

// NewHTTPClient — TLS по умолчанию, таймауты, без кук и без переходов по редиректам (Кабинет
// их не шлёт: редирект — ответ как есть, KindUnexpected).
func NewHTTPClient() *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.TLSHandshakeTimeout = 10 * time.Second
	tr.ResponseHeaderTimeout = Timeout
	return &http.Client{
		Timeout:   Timeout,
		Transport: tr,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func (c *Client) http() *http.Client {
	c.once.Do(func() {
		c.hc = c.HTTP
		if c.hc == nil {
			c.hc = NewHTTPClient()
		}
	})
	return c.hc
}

func (c *Client) lang() string {
	if c.Lang == "" {
		return "ru"
	}
	return c.Lang
}

// reply — ответ Кабинета: код и разобранное тело (если JSON).
type reply struct {
	status int
	body   map[string]any
}

func (r reply) str(key string) string {
	s, _ := r.body[key].(string)
	return strings.TrimSpace(s)
}

// post — один POST без повторов. net/http не повторяет POST сам (Request.isReplayable: только
// GET/HEAD/OPTIONS/TRACE или Idempotency-Key), а GetBody обнуляется: тело нельзя отправить ещё
// раз ни при обрыве, ни при редиректе. Отзыв и удаление неидемпотентны: тихий повтор погашенным
// токеном дал бы 401 вместо 200 (так было у Android 26.11).
func (c *Client) post(ctx context.Context, path string, payload any, bearer string) (reply, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return reply{}, &Error{Kind: KindUnexpected, Net: "marshal"}
	}
	base := c.BaseURL
	if base == "" {
		base = jetboxlink.AppAPIBase
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(base, "/")+"/"+path, bytes.NewReader(raw))
	if err != nil {
		return reply{}, &Error{Kind: KindUnexpected, Net: "request"}
	}
	req.GetBody = nil
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set("Accept", "application/json")
	if c.UserAgent != "" {
		req.Header.Set("User-Agent", c.UserAgent)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := c.http().Do(req)
	if err != nil {
		return reply{}, &Error{Kind: KindNetwork, Net: netKind(err)}
	}
	defer resp.Body.Close()
	r := reply{status: resp.StatusCode}
	data, _ := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if len(data) <= maxBody {
		_ = json.Unmarshal(data, &r.body)
	}
	return r, nil
}

// netKind — вид сбоя сети без адреса (текст ошибки net/http содержит URL).
func netKind(err error) string {
	var ne net.Error
	switch {
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &ne) && ne.Timeout():
		return "timeout"
	}
	var dns *net.DNSError
	if errors.As(err, &dns) {
		return "dns"
	}
	var op *net.OpError
	if errors.As(err, &op) {
		return "net " + op.Op
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return "connection closed"
	}
	return fmt.Sprintf("%T", errors.Unwrap(err))
}

func unexpected(r reply) error {
	return &Error{Kind: KindUnexpected, Status: r.status, AttemptsLeft: -1}
}

func statusErr(k Kind, r reply) error { return &Error{Kind: k, Status: r.status, AttemptsLeft: -1} }

// RequestCode — «Получить код»: письмо с кодом из 6 цифр на email (если у адреса есть доступ).
func (c *Client) RequestCode(ctx context.Context, email string) error {
	r, err := c.post(ctx, "login/request", map[string]string{
		"email": email, "lang": c.lang(), "platform": c.Platform,
	}, "")
	if err != nil {
		return err
	}
	switch {
	case r.status >= 200 && r.status < 300:
		return nil
	case r.status == http.StatusUnprocessableEntity:
		return statusErr(KindBadRequest, r)
	case r.status == http.StatusTooManyRequests:
		return statusErr(KindTooMany, r)
	case r.status == http.StatusBadGateway:
		return statusErr(KindUnavailable, r)
	}
	return unexpected(r)
}

// Verify — код из письма: ссылка подключения и токен приложения этого устройства.
func (c *Client) Verify(ctx context.Context, email, code string) (Login, error) {
	r, err := c.post(ctx, "login/verify", map[string]string{
		"email": email, "code": code, "device_name": c.DeviceName, "platform": c.Platform,
	}, "")
	if err != nil {
		return Login{}, err
	}
	switch r.status {
	case http.StatusOK:
		l := Login{ConnectURL: r.str("connect_url"), AppToken: r.str("app_token")}
		if l.ConnectURL == "" {
			return Login{}, unexpected(r)
		}
		return l, nil
	case http.StatusUnauthorized:
		left := -1
		if v, ok := r.body["attempts_left"].(float64); ok && v >= 0 {
			left = int(v)
		}
		return Login{}, &Error{Kind: KindBadCode, Status: r.status, AttemptsLeft: left}
	case http.StatusGone:
		if r.str("reason") == "used" {
			return Login{}, statusErr(KindUsed, r)
		}
		return Login{}, statusErr(KindExpired, r)
	case http.StatusConflict:
		// 409 двух видов: предел устройств и «коробка перестала быть боевой».
		if r.str("error") == "not_available" {
			return Login{}, statusErr(KindNotAvailable, r)
		}
		return Login{}, statusErr(KindDeviceLimit, r)
	case http.StatusUnprocessableEntity:
		return Login{}, statusErr(KindBadRequest, r)
	case http.StatusTooManyRequests:
		return Login{}, statusErr(KindTooMany, r)
	case http.StatusBadGateway:
		return Login{}, statusErr(KindUnavailable, r)
	}
	return Login{}, unexpected(r)
}

// Revoke — «Выйти»: Кабинет отзывает это устройство и освобождает место. nil — отозвано
// (и повтор погашенным токеном); KindUnauthorized — токен Кабинету неизвестен.
func (c *Client) Revoke(ctx context.Context, token string) error {
	r, err := c.post(ctx, "device/revoke", struct{}{}, token)
	if err != nil {
		return err
	}
	switch {
	case r.status >= 200 && r.status < 300:
		return nil
	case r.status == http.StatusUnauthorized:
		return statusErr(KindUnauthorized, r)
	case r.status == http.StatusTooManyRequests:
		return statusErr(KindTooMany, r)
	case r.status == http.StatusBadGateway:
		return statusErr(KindUnavailable, r)
	}
	return unexpected(r)
}

// DeleteAccount — «Удалить аккаунт»: человек снимается целиком. nil — удалён;
// KindUnauthorized — токен погашен (сразу после отправленного удаления — значит, удалён);
// KindLastOwner — единственный владелец, ничего не удалено (Support — адрес поддержки).
func (c *Client) DeleteAccount(ctx context.Context, token string) error {
	r, err := c.post(ctx, "account/delete", struct{}{}, token)
	if err != nil {
		return err
	}
	switch {
	case r.status >= 200 && r.status < 300:
		return nil
	case r.status == http.StatusUnauthorized:
		return statusErr(KindUnauthorized, r)
	case r.status == http.StatusConflict && r.str("error") == "last_owner":
		return &Error{Kind: KindLastOwner, Status: r.status, AttemptsLeft: -1, Support: r.str("support")}
	case r.status == http.StatusTooManyRequests:
		return statusErr(KindTooMany, r)
	case r.status == http.StatusBadGateway:
		return statusErr(KindUnavailable, r)
	}
	return unexpected(r)
}
