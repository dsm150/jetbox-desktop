package controller

import (
	"context"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/dsm150/jetbox-desktop/core/cabinetapi"
	"github.com/dsm150/jetbox-desktop/core/flow"
	"github.com/dsm150/jetbox-desktop/core/jetboxlink"
	"github.com/dsm150/jetbox-desktop/core/support"
)

// Cabinet — API приложения в Кабинете (core/cabinetapi.Client).
type Cabinet interface {
	RequestCode(ctx context.Context, email string) error
	Verify(ctx context.Context, email, code string) (cabinetapi.Login, error)
	Revoke(ctx context.Context, token string) error
	DeleteAccount(ctx context.Context, token string) error
	// Support — «Помощь»: сообщение в чат поддержки; ответ — обещание срока ответа.
	Support(ctx context.Context, token string, req cabinetapi.SupportRequest) (cabinetapi.SupportReply, error)
}

// resendCooldown — новый код не чаще (EmailLoginForm Android: 60 с).
const resendCooldown = 60 * time.Second

// codeLength — код из письма: 6 цифр (06-cabinet.md §2а).
const codeLength = 6

var emailRe = regexp.MustCompile(`^[^\s@]+@[^\s@]+\.[^\s@.]{2,}$`)

// ValidEmail — «похоже на адрес», до сети (как Android); остальное решает Кабинет.
func ValidEmail(email string) bool { return len(email) <= 254 && emailRe.MatchString(email) }

func (c *Controller) hasToken() bool {
	_, ok, err := c.tokens.Load()
	if err != nil {
		c.logf("app token: не прочитать: %v", err)
	}
	return ok
}

// settleToken — после Connect: коробка теперь — эта ссылка (фиксация прошла)? Тогда токен
// входа по почте записать; ссылка без токена на другое подключение — прежний токен стереть
// (он от другого устройства); та же ссылка без токена — оставить (как JetBoxStore.remember
// Android). Фиксации не было (откат) — ничего не трогать.
func (c *Controller) settleToken(before flow.Box, hadBefore bool, link jetboxlink.Payload, token string) {
	cur, has, _ := c.eng.Box()
	if !has || !flow.SameConnection(cur, link) {
		return
	}
	switch {
	case token != "":
		if err := c.tokens.Save(token); err != nil {
			c.logf("app token: не сохранён (%v): «Выйти» будет только на этом компьютере", err)
		}
		c.mu.Lock()
		mask := c.pendingMask
		c.mu.Unlock()
		if err := c.emailMask.Save(mask); err != nil {
			c.logf("почта для диагностики: не сохранена: %v", err)
		}
	case hadBefore && flow.SameConnection(before, link):
		return
	default:
		if err := c.tokens.Clear(); err != nil {
			c.logf("app token: не стёрт: %v", err)
		}
	}
	ok := c.hasToken()
	c.update(func(s *State) { s.HasAppToken = ok })
}

// LoginStart — «Войти по рабочей почте» на экране «JetBox не подключён».
func (c *Controller) LoginStart() {
	if c.cabinet == nil {
		return
	}
	c.mutate(func(s *State) bool {
		if s.Busy || s.Screen != ScreenNoBox {
			return false
		}
		c.loginGen++
		clearError(s)
		s.Screen, s.Login = ScreenLogin, LoginState{Step: "email"}
		return true
	})
}

// LoginCancel — «Отмена»: назад; ответ Кабинета в пути отбрасывается.
func (c *Controller) LoginCancel() {
	_, has, _ := c.eng.Box()
	c.mutate(func(s *State) bool {
		if s.Screen != ScreenLogin {
			return false
		}
		c.loginGen++
		s.Screen, s.Login = restOf(has), LoginState{}
		return true
	})
}

// LoginChangeEmail — «Указать другой адрес»: к вводу адреса (прежний — в поле).
func (c *Controller) LoginChangeEmail() {
	c.mutate(func(s *State) bool {
		if s.Screen != ScreenLogin {
			return false
		}
		c.loginGen++
		s.Login = LoginState{Step: "email", Email: s.Login.Email}
		return true
	})
}

// loginTurn — начать запрос экрана входа: проверка шага и флаг в пути; gen — чей ответ.
func (c *Controller) loginTurn(ok func(l *LoginState) bool) (gen uint64, l LoginState, started bool) {
	started = c.mutate(func(s *State) bool {
		if s.Screen != ScreenLogin || s.Busy || s.Login.Sending || s.Login.Verifying || !ok(&s.Login) {
			return false
		}
		l = s.Login
		gen = c.loginGen
		return true
	})
	return gen, l, started
}

// loginReply — ответ Кабинета, если экран входа всё тот же.
func (c *Controller) loginReply(gen uint64, f func(s *State)) {
	c.mutate(func(s *State) bool {
		if gen != c.loginGen || s.Screen != ScreenLogin {
			return false
		}
		f(s)
		return true
	})
}

func requestError(err error) string {
	switch cabinetapi.KindOf(err) {
	case cabinetapi.KindBadRequest:
		return LoginErrInvalid
	case cabinetapi.KindTooMany:
		return LoginErrTooMany
	}
	return LoginErrUnavailable
}

// LoginEmail — «Получить код».
func (c *Controller) LoginEmail(ctx context.Context, email string) {
	email = strings.TrimSpace(email)
	gen, _, ok := c.loginTurn(func(l *LoginState) bool {
		if l.Step != "email" {
			return false
		}
		l.Email, l.Error = email, ""
		if !ValidEmail(email) {
			l.Error = LoginErrInvalid
			return true
		}
		l.Sending = true
		return true
	})
	if !ok || !ValidEmail(email) {
		return
	}
	err := c.cabinet.RequestCode(ctx, email)
	if err != nil {
		c.logf("вход по почте: запрос кода: %v", err)
	}
	c.loginReply(gen, func(s *State) {
		s.Login.Sending = false
		if err != nil {
			s.Login.Error = requestError(err)
			return
		}
		s.Login = LoginState{Step: "code", Email: email, ResendAt: c.now().Add(resendCooldown).Unix()}
	})
}

// LoginResend — «Прислать новый код» (не раньше ResendAt).
func (c *Controller) LoginResend(ctx context.Context) {
	now := c.now().Unix()
	gen, l, ok := c.loginTurn(func(l *LoginState) bool {
		if l.Step != "code" || now < l.ResendAt {
			return false
		}
		l.Sending, l.Error = true, ""
		return true
	})
	if !ok {
		return
	}
	err := c.cabinet.RequestCode(ctx, l.Email)
	if err != nil {
		c.logf("вход по почте: новый код: %v", err)
	}
	c.loginReply(gen, func(s *State) {
		s.Login.Sending = false
		switch {
		case err == nil:
			s.Login = LoginState{Step: "code", Email: l.Email, ResendAt: c.now().Add(resendCooldown).Unix()}
		case cabinetapi.KindOf(err) == cabinetapi.KindTooMany:
			// Лимит Кабинета — новый отсчёт, чтобы не долбить его кнопкой.
			s.Login.Error, s.Login.ResendAt = LoginErrTooMany, c.now().Add(resendCooldown).Unix()
		case cabinetapi.KindOf(err) == cabinetapi.KindBadRequest:
			s.Login = LoginState{Step: "email", Email: l.Email, Error: LoginErrInvalid}
		default:
			s.Login.Error = LoginErrUnavailable
		}
	})
}

// needsNewCode — код больше не примут: только «Прислать новый код».
func needsNewCode(e string) bool {
	return e == LoginErrExpired || e == LoginErrUsed || e == LoginErrNoAttempts
}

func verifyError(err error) (string, int) {
	var e *cabinetapi.Error
	if ce, ok := err.(*cabinetapi.Error); ok {
		e = ce
	}
	switch cabinetapi.KindOf(err) {
	case cabinetapi.KindBadCode:
		if e != nil && e.AttemptsLeft == 0 {
			return LoginErrNoAttempts, 0
		}
		if e != nil {
			return LoginErrBadCode, e.AttemptsLeft
		}
		return LoginErrBadCode, -1
	case cabinetapi.KindExpired:
		return LoginErrExpired, -1
	case cabinetapi.KindUsed:
		return LoginErrUsed, -1
	case cabinetapi.KindDeviceLimit:
		return LoginErrDeviceLimit, -1
	case cabinetapi.KindNotAvailable:
		return LoginErrNotAvailable, -1
	case cabinetapi.KindTooMany:
		return LoginErrTooMany, -1
	case cabinetapi.KindUnavailable:
		return LoginErrTryAgain, -1
	}
	return LoginErrUnavailable, -1
}

// LoginCode — «Войти»: ровно 6 цифр (пробелы и дефисы из копирования прощаются). Удача —
// ссылка из ответа verify идёт тем же путём, что ссылка из ОС (доверенная: подпись не
// обязательна, как Android/iOS), с app_token этого устройства.
func (c *Controller) LoginCode(ctx context.Context, input string) {
	code := strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		if r == ' ' || r == '-' {
			return -1
		}
		return 'x'
	}, input)
	if len(code) != codeLength || strings.Contains(code, "x") {
		return
	}
	gen, l, ok := c.loginTurn(func(l *LoginState) bool {
		if l.Step != "code" || needsNewCode(l.Error) {
			return false
		}
		l.Verifying, l.Error = true, ""
		return true
	})
	if !ok {
		return
	}
	login, err := c.cabinet.Verify(ctx, l.Email, code)
	if err != nil {
		c.logf("вход по почте: код: %v", err)
		kind, left := verifyError(err)
		c.loginReply(gen, func(s *State) {
			s.Login.Verifying, s.Login.Error, s.Login.AttemptsLeft = false, kind, left
		})
		return
	}
	p, out := jetboxlink.ParseWith(login.ConnectURL, jetboxlink.ParseOptions{Keys: c.linkKeys, Trusted: true})
	c.logf("вход по почте: код принят, ссылка %v, подписана %v, токен %v", out == jetboxlink.OK, p.Signed(), login.AppToken != "")
	if out == jetboxlink.NotOurs {
		c.loginReply(gen, func(s *State) { s.Login.Verifying, s.Login.Error = false, LoginErrUnavailable })
		return
	}
	stale := false
	c.mutate(func(s *State) bool {
		stale = gen != c.loginGen || s.Screen != ScreenLogin
		return false
	})
	if stale {
		return // ушли с экрана (ссылка из ОС, «Отмена») — ответ не нужен
	}
	c.mu.Lock()
	c.pendingMask = support.MaskEmail(l.Email)
	c.mu.Unlock()
	c.handleLink(ctx, "", p, out, login.AppToken)
}

// SignOut — «Выйти». Есть токен (вход по почте) — сначала Кабинет отзывает устройство
// (device/revoke): 200 или 401 (токена не знает) — выход: снятие с учёта службой, коробка и
// токен забыты; 502/429/сеть — ничего не тронуто, окно предлагает «Повторить» или «Выйти
// только на этом компьютере» (Forget). Токена нет — сразу выход на компьютере (Forget).
// Туннель опускается ДО запроса: отзыв снимает пир, и при выходе через коробку ответ Кабинета
// терялся вместе с туннелем («Не удалось выйти», хотя устройство отозвано — живая проверка
// 26.11, ВМ 908). При отказе Кабинета туннель поднимается обратно, если был включён.
func (c *Controller) SignOut(ctx context.Context) {
	token, ok, err := c.tokens.Load()
	if err != nil {
		// Токен есть, но не прочитать (запертая связка ключей macOS, DPAPI не расшифровал):
		// молча уйти в локальный выход и стереть токен нельзя — устройство в Кабинете осталось
		// бы неотозванным. Экран «не удалось выйти»: «Повторить» или «Только на этом компьютере».
		c.tokenUnreadable(OpSignOut, err)
		return
	}
	if !ok || c.cabinet == nil {
		c.Forget(ctx)
		return
	}
	if !c.begin(nil) {
		return
	}
	wasOn := c.tunnelDownForCabinet(ctx)
	err = c.cabinet.Revoke(ctx, token)
	switch k := cabinetapi.KindOf(err); {
	case err == nil, k == cabinetapi.KindUnauthorized:
		c.logf("выйти: Кабинет отозвал устройство (%v)", k)
		c.forget(ctx, ScreenNoBox, true)
	default:
		c.logf("выйти: Кабинет не отозвал устройство: %v", err)
		c.tunnelBack(ctx, wasOn)
		c.update(func(s *State) {
			s.Busy = false
			clearError(s)
			s.Screen, s.ErrorOp, s.ErrorKind, s.ErrorDetail = ScreenError, OpSignOut, k.String(), err.Error()
		})
	}
	c.drainLink(ctx)
}

// DeleteAccount — «Удалить аккаунт» (подтверждение — в окне): account/delete по токену. 200 —
// «Аккаунт удалён» и выход; 401 сразу после нашего запроса — тоже удалён (первый ответ мог
// потеряться при обрыве туннеля: удаление снимает пир); 409 last_owner — «напишите в
// поддержку» (адрес из ответа); 502/429/сеть — ничего не тронуто, повторить можно вручную.
// POST сам не повторяется. Без токена — ничего: окно открывает веб-страницу удаления.
func (c *Controller) DeleteAccount(ctx context.Context) {
	token, ok, err := c.tokens.Load()
	if err != nil {
		c.tokenUnreadable(OpDeleteAccount, err)
		return
	}
	if !ok || c.cabinet == nil {
		return
	}
	if !c.begin(nil) {
		return
	}
	wasOn := c.tunnelDownForCabinet(ctx)
	err = c.cabinet.DeleteAccount(ctx, token)
	k := cabinetapi.KindOf(err)
	switch {
	case err == nil, k == cabinetapi.KindUnauthorized:
		c.logf("удалить аккаунт: Кабинет удалил (%v)", k)
		c.forget(ctx, ScreenAccountDeleted, true)
	default:
		c.logf("удалить аккаунт: не удалено: %v", err)
		c.tunnelBack(ctx, wasOn)
		support := ""
		if e, ok := err.(*cabinetapi.Error); ok {
			support = e.Support
		}
		c.update(func(s *State) {
			s.Busy = false
			clearError(s)
			s.Screen, s.ErrorOp, s.ErrorKind, s.ErrorDetail = ScreenError, OpDeleteAccount, k.String(), err.Error()
			s.Support = support
		})
	}
	c.drainLink(ctx)
}

// tunnelDownForCabinet — опустить туннель перед отзывом или удалением в Кабинете: запрос
// уходит напрямую, а не через выход коробки, который этот же запрос и обрывает. Возвращает,
// была ли защита включена (для tunnelBack при отказе Кабинета).
func (c *Controller) tunnelDownForCabinet(ctx context.Context) bool {
	st, err := c.status.Status(ctx)
	if err != nil {
		return false
	}
	switch st.GetStatus() {
	case "Connected", "Connecting":
	default:
		return false
	}
	if err := c.eng.Disconnect(ctx); err != nil {
		c.logf("кабинет: опустить туннель перед запросом: %v", err)
	}
	return true
}

// tunnelBack — Кабинет отказал (сеть, 429, 502, 409): вернуть защиту, если она была включена.
func (c *Controller) tunnelBack(ctx context.Context, wasOn bool) {
	if !wasOn {
		return
	}
	if err := c.eng.Reconnect(ctx); err != nil {
		c.logf("кабинет: поднять туннель обратно: %v", err)
	}
}

// tokenUnreadable — токен входа по почте не прочитать: экран ошибки операции, без Forget и без
// стирания токена (он может прочитаться позже — «Повторить»).
func (c *Controller) tokenUnreadable(op string, err error) {
	c.logf("app token: не прочитать: %v", err)
	c.update(func(s *State) {
		s.Busy = false
		clearError(s)
		s.Screen, s.ErrorOp, s.ErrorKind, s.ErrorDetail = ScreenError, op, "TokenUnreadable", err.Error()
	})
}

// TextStore — одна строка в файле настроек: маска почты входа (`ab***@домен`, полный адрес не
// хранится), адрес поддержки из ответа Кабинета.
type TextStore interface {
	Load() string
	Save(mask string) error
}

// MemoryText — TextStore в памяти (тесты, сборки без файла настроек).
type MemoryText struct {
	mu   sync.Mutex
	mask string
}

func (m *MemoryText) Load() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.mask
}

func (m *MemoryText) Save(mask string) error {
	m.mu.Lock()
	m.mask = mask
	m.mu.Unlock()
	return nil
}

// EmailMask — маска почты входа, если компьютер вошёл по почте; иначе пусто.
func (c *Controller) EmailMask() string {
	if !c.State().HasAppToken {
		return ""
	}
	return c.emailMask.Load()
}
