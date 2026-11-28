package controller

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/netbirdio/netbird/client/proto"

	"github.com/dsm150/jetbox-desktop/core/apptoken"
	"github.com/dsm150/jetbox-desktop/core/cabinetapi"
	"github.com/dsm150/jetbox-desktop/core/flow"
	"github.com/dsm150/jetbox-desktop/core/jetboxlink/linktest"
)

// Только выдуманные значения.
const (
	testEmail = "ivan@example.com"
	testCode  = "123456"
	testToken = "jbd_TEST-made-up-token"
)

var verifyLink = linktest.Sign("https://box.jet-net.net/connect#k=2EF79C2F-1A34-4B21-9C0D-1BF529332998&m=https%3A%2F%2Fnetbird.jet-net.net&e=sv-acme-exit&n=Acme&b=100.64.0.7&p=phone")

type fakeCabinet struct {
	mu        sync.Mutex
	calls     []string
	reqErr    error
	verify    cabinetapi.Login
	verifyErr error
	revokeErr error
	deleteErr error
	tokens    []string // Bearer, с которыми звали revoke/delete

	supportReply cabinetapi.SupportReply
	supportErr   error
	supportReqs  []cabinetapi.SupportRequest
}

func (f *fakeCabinet) Support(_ context.Context, token string, req cabinetapi.SupportRequest) (cabinetapi.SupportReply, error) {
	f.note("support")
	f.mu.Lock()
	f.tokens = append(f.tokens, token)
	f.supportReqs = append(f.supportReqs, req)
	f.mu.Unlock()
	return f.supportReply, f.supportErr
}

func (f *fakeCabinet) note(s string) {
	f.mu.Lock()
	f.calls = append(f.calls, s)
	f.mu.Unlock()
}
func (f *fakeCabinet) RequestCode(_ context.Context, email string) error {
	f.note("request " + email)
	return f.reqErr
}
func (f *fakeCabinet) Verify(_ context.Context, email, code string) (cabinetapi.Login, error) {
	f.note("verify " + email + " " + code)
	return f.verify, f.verifyErr
}
func (f *fakeCabinet) Revoke(_ context.Context, token string) error {
	f.note("revoke")
	f.tokens = append(f.tokens, token)
	return f.revokeErr
}
func (f *fakeCabinet) DeleteAccount(_ context.Context, token string) error {
	f.note("delete")
	f.tokens = append(f.tokens, token)
	return f.deleteErr
}

type clock struct{ t time.Time }

func (c *clock) Now() time.Time { return c.t }

func newAccount(e *fakeEngine, cab *fakeCabinet, tok *apptoken.Memory) (*Controller, *clock, *[]string) {
	clk := &clock{t: time.Unix(1793000000, 0)}
	var logs []string
	var mu sync.Mutex
	c, _ := newCtlOpts(e, &fakeStatus{st: &proto.StatusResponse{Status: "NeedsLogin"}}, Options{
		Cabinet: cab, Tokens: tok, Now: clk.Now,
		Logf: func(f string, a ...any) {
			mu.Lock()
			logs = append(logs, sprintf(f, a...))
			mu.Unlock()
		},
	})
	c.Init(context.Background())
	return c, clk, &logs
}

func cerr(k cabinetapi.Kind) error { return &cabinetapi.Error{Kind: k, Status: 400, AttemptsLeft: -1} }

func noSecretsIn(t *testing.T, logs []string, st State) {
	t.Helper()
	all := strings.Join(logs, "\n") + st.ErrorDetail
	for _, s := range []string{testToken, testCode, testEmail, "2EF79C2F"} {
		if strings.Contains(all, s) {
			t.Fatalf("секрет %q в журнале или подробностях: %s", s, all)
		}
	}
}

// Почта → код → «Ваш JetBox» по ссылке из verify → Connect → токен записан.
func TestEmailLoginToConnect(t *testing.T) {
	e := &fakeEngine{res: flow.Result{ExitID: "sv-acme-exit"}}
	cab := &fakeCabinet{verify: cabinetapi.Login{ConnectURL: verifyLink, AppToken: testToken}}
	tok := &apptoken.Memory{}
	c, _, logs := newAccount(e, cab, tok)
	if st := c.State(); !st.LoginAvailable || st.Screen != ScreenNoBox {
		t.Fatalf("%+v", st)
	}
	c.LoginStart()
	c.LoginEmail(context.Background(), "  "+testEmail+" ")
	st := c.State()
	if st.Screen != ScreenLogin || st.Login.Step != "code" || st.Login.Email != testEmail || st.Login.ResendAt == 0 {
		t.Fatalf("%+v", st.Login)
	}
	c.LoginCode(context.Background(), "123-456")
	st = c.State()
	if st.Screen != ScreenReady || st.LinkBoxName != "Acme" || st.Login.Step != "" || len(e.calls) != 0 {
		t.Fatalf("после кода: %+v %v", st, e.calls)
	}
	if tok.Has {
		t.Fatal("токен записан до подключения")
	}
	c.Connect(context.Background())
	if st := c.State(); st.Screen != ScreenHome || !st.HasAppToken || tok.Token != testToken {
		t.Fatalf("после Connect: %+v %q", st, tok.Token)
	}
	if len(e.links) != 1 || !e.links[0].Signed() || e.links[0].ManagementURL != "https://netbird.jet-net.net" {
		t.Fatalf("ссылка в Connect: %v", e.links)
	}
	if strings.Join(cab.calls, ",") != "request "+testEmail+",verify "+testEmail+" "+testCode {
		t.Fatalf("Кабинет: %v", cab.calls)
	}
	noSecretsIn(t, *logs, c.State())
}

// connect_url ответа verify — доверенная: без подписи тоже подключаемся (как Android).
func TestEmailLoginTrustedUnsignedLink(t *testing.T) {
	e := &fakeEngine{}
	unsigned := "https://box.jet-net.net/connect#k=2EF79C2F-1A34-4B21-9C0D-1BF529332998&m=https%3A%2F%2Fnetbird.jet-net.net&n=Acme"
	cab := &fakeCabinet{verify: cabinetapi.Login{ConnectURL: unsigned, AppToken: testToken}}
	c, _, _ := newAccount(e, cab, &apptoken.Memory{})
	c.LoginStart()
	c.LoginEmail(context.Background(), testEmail)
	c.LoginCode(context.Background(), testCode)
	if st := c.State(); st.Screen != ScreenReady {
		t.Fatalf("%+v", st)
	}
	// Ссылка не наша — ошибка на экране кода.
	cab.verify.ConnectURL = "https://example.com/x"
	c.CancelSwitch() // «Ваш JetBox» закрыт: ссылка забыта
	c.LoginStart()
	c.LoginEmail(context.Background(), testEmail)
	c.LoginCode(context.Background(), testCode)
	if st := c.State(); st.Screen != ScreenLogin || st.Login.Error != LoginErrUnavailable {
		t.Fatalf("%+v", st)
	}
}

func TestLoginEmailErrors(t *testing.T) {
	cab := &fakeCabinet{}
	c, _, _ := newAccount(&fakeEngine{}, cab, &apptoken.Memory{})
	c.LoginStart()
	c.LoginEmail(context.Background(), "not-an-email")
	if st := c.State(); st.Login.Error != LoginErrInvalid || len(cab.calls) != 0 {
		t.Fatalf("%+v %v", st.Login, cab.calls)
	}
	for k, want := range map[cabinetapi.Kind]string{
		cabinetapi.KindBadRequest: LoginErrInvalid, cabinetapi.KindTooMany: LoginErrTooMany,
		cabinetapi.KindNetwork: LoginErrUnavailable, cabinetapi.KindUnavailable: LoginErrUnavailable,
	} {
		cab.reqErr = cerr(k)
		c.LoginEmail(context.Background(), testEmail)
		if st := c.State(); st.Login.Step != "email" || st.Login.Error != want || st.Login.Sending {
			t.Errorf("%v: %+v", k, st.Login)
		}
	}
}

func TestLoginCodeErrors(t *testing.T) {
	cases := []struct {
		err  error
		want string
		left int
	}{
		{&cabinetapi.Error{Kind: cabinetapi.KindBadCode, AttemptsLeft: 3}, LoginErrBadCode, 3},
		{&cabinetapi.Error{Kind: cabinetapi.KindBadCode, AttemptsLeft: -1}, LoginErrBadCode, -1},
		{&cabinetapi.Error{Kind: cabinetapi.KindBadCode, AttemptsLeft: 0}, LoginErrNoAttempts, 0},
		{cerr(cabinetapi.KindExpired), LoginErrExpired, -1},
		{cerr(cabinetapi.KindUsed), LoginErrUsed, -1},
		{cerr(cabinetapi.KindDeviceLimit), LoginErrDeviceLimit, -1},
		{cerr(cabinetapi.KindNotAvailable), LoginErrNotAvailable, -1},
		{cerr(cabinetapi.KindTooMany), LoginErrTooMany, -1},
		{cerr(cabinetapi.KindUnavailable), LoginErrTryAgain, -1},
		{cerr(cabinetapi.KindNetwork), LoginErrUnavailable, -1},
		{cerr(cabinetapi.KindUnexpected), LoginErrUnavailable, -1},
	}
	for _, tc := range cases {
		cab := &fakeCabinet{verifyErr: tc.err}
		e := &fakeEngine{}
		c, _, logs := newAccount(e, cab, &apptoken.Memory{})
		c.LoginStart()
		c.LoginEmail(context.Background(), testEmail)
		c.LoginCode(context.Background(), testCode)
		st := c.State()
		if st.Screen != ScreenLogin || st.Login.Error != tc.want || st.Login.AttemptsLeft != tc.left || st.Login.Verifying || len(e.calls) != 0 {
			t.Errorf("%v: %+v", tc.err, st.Login)
		}
		noSecretsIn(t, *logs, st)
		// Код, который больше не примут, — повторить нельзя, только новый код.
		if needsNewCode(tc.want) {
			c.LoginCode(context.Background(), testCode)
			if n := len(cab.calls); n != 2 {
				t.Errorf("%v: повтор кода ушёл в Кабинет (%d)", tc.err, n)
			}
		}
	}
}

func TestLoginCodeNeedsSixDigits(t *testing.T) {
	cab := &fakeCabinet{}
	c, _, _ := newAccount(&fakeEngine{}, cab, &apptoken.Memory{})
	c.LoginStart()
	c.LoginEmail(context.Background(), testEmail)
	for _, bad := range []string{"12345", "1234567", "12a456", ""} {
		c.LoginCode(context.Background(), bad)
	}
	if len(cab.calls) != 1 {
		t.Fatalf("%v", cab.calls)
	}
}

func TestLoginResendCooldown(t *testing.T) {
	cab := &fakeCabinet{}
	c, clk, _ := newAccount(&fakeEngine{}, cab, &apptoken.Memory{})
	c.LoginStart()
	c.LoginEmail(context.Background(), testEmail)
	c.LoginResend(context.Background())
	if len(cab.calls) != 1 {
		t.Fatalf("новый код раньше минуты: %v", cab.calls)
	}
	clk.t = clk.t.Add(61 * time.Second)
	cab.reqErr = cerr(cabinetapi.KindTooMany)
	c.LoginResend(context.Background())
	st := c.State()
	if len(cab.calls) != 2 || st.Login.Error != LoginErrTooMany || st.Login.ResendAt != clk.t.Add(resendCooldown).Unix() {
		t.Fatalf("%v %+v", cab.calls, st.Login)
	}
	clk.t = clk.t.Add(61 * time.Second)
	cab.reqErr = nil
	c.LoginResend(context.Background())
	if st := c.State(); st.Login.Error != "" || st.Login.Step != "code" || len(cab.calls) != 3 {
		t.Fatalf("%+v", st.Login)
	}
	c.LoginChangeEmail()
	if st := c.State(); st.Login.Step != "email" || st.Login.Email != testEmail {
		t.Fatalf("%+v", st.Login)
	}
	c.LoginCancel()
	if st := c.State(); st.Screen != ScreenNoBox || st.Login.Step != "" {
		t.Fatalf("%+v", st)
	}
}

// Ссылка без токена на другое подключение стирает токен; та же ссылка — оставляет.
func TestTokenClearedByOtherLink(t *testing.T) {
	e := &fakeEngine{}
	tok := &apptoken.Memory{}
	cab := &fakeCabinet{verify: cabinetapi.Login{ConnectURL: verifyLink, AppToken: testToken}}
	c, _, _ := newAccount(e, cab, tok)
	c.LoginStart()
	c.LoginEmail(context.Background(), testEmail)
	c.LoginCode(context.Background(), testCode)
	c.Connect(context.Background())
	if !tok.Has {
		t.Fatal("токен не записан")
	}
	// Та же ссылка, открытая из ОС, — токен на месте.
	c.OnLink(context.Background(), verifyLink)
	if !tok.Has || !c.State().HasAppToken {
		t.Fatal("та же ссылка стёрла токен")
	}
	// Другое подключение по ссылке — токен стёрт.
	c.OnLink(context.Background(), demoLink)
	c.ConfirmSwitch(context.Background())
	if tok.Has || c.State().HasAppToken {
		t.Fatal("токен прежнего подключения остался")
	}
}

// Замена откатилась (коробка прежняя) — токен не трогаем; сбой после фиксации — записываем.
func TestTokenOnlyAfterCommit(t *testing.T) {
	tok := &apptoken.Memory{Token: "jbd_old", Has: true}
	e := &fakeEngine{err: &flow.Error{Kind: flow.KindServerUnreachable}}
	cab := &fakeCabinet{verify: cabinetapi.Login{ConnectURL: verifyLink, AppToken: testToken}}
	c, _, _ := newAccount(e, cab, tok)
	c.LoginStart()
	c.LoginEmail(context.Background(), testEmail)
	c.LoginCode(context.Background(), testCode)
	c.Connect(context.Background())
	if tok.Token != "jbd_old" {
		t.Fatalf("откат, а токен сменён: %q", tok.Token)
	}
	e.commitOnErr = true
	c.Connect(context.Background()) // «Попробовать снова»
	if tok.Token != testToken {
		t.Fatalf("после фиксации токен не записан: %q", tok.Token)
	}
}

func TestSignOutWithToken(t *testing.T) {
	for _, revokeErr := range []error{nil, cerr(cabinetapi.KindUnauthorized)} {
		e := &fakeEngine{box: flow.Box{Name: "Acme"}, hasBox: true, forgetErr: errors.New("logout: peer not found")}
		tok := &apptoken.Memory{Token: testToken, Has: true}
		cab := &fakeCabinet{revokeErr: revokeErr}
		c, _, logs := newAccount(e, cab, tok)
		c.SignOut(context.Background())
		st := c.State()
		// Пир уже отозван Кабинетом: отказ Logout не показываем.
		// Кабинет снял устройство — ForgetRevoked (flow запомнит снятый пир), не Forget.
		if st.Screen != ScreenNoBox || st.HasAppToken || tok.Has || e.count("ForgetRevoked") != 1 || e.count("Forget") != 0 || st.Busy {
			t.Fatalf("%v: %+v", revokeErr, st)
		}
		if len(cab.tokens) != 1 || cab.tokens[0] != testToken {
			t.Fatalf("Bearer: %v", cab.tokens)
		}
		noSecretsIn(t, *logs, st)
	}
}

func TestSignOutRevokeFailedOffersLocal(t *testing.T) {
	for _, k := range []cabinetapi.Kind{cabinetapi.KindNetwork, cabinetapi.KindTooMany, cabinetapi.KindUnavailable} {
		e := &fakeEngine{box: flow.Box{Name: "Acme"}, hasBox: true}
		tok := &apptoken.Memory{Token: testToken, Has: true}
		cab := &fakeCabinet{revokeErr: cerr(k)}
		c, _, _ := newAccount(e, cab, tok)
		c.SignOut(context.Background())
		st := c.State()
		if st.Screen != ScreenError || st.ErrorOp != OpSignOut || st.ErrorKind != k.String() || !tok.Has || e.count("Forget") != 0 {
			t.Fatalf("%v: %+v", k, st)
		}
		// «Выйти только на этом компьютере».
		c.Forget(context.Background())
		if st := c.State(); st.Screen != ScreenNoBox || tok.Has || e.count("Forget") != 1 || len(cab.calls) != 1 {
			t.Fatalf("локальный выход: %+v %v", st, cab.calls)
		}
	}
}

// Без токена (подключение по ссылке) — выход на компьютере, Кабинет не зовём; отказ Logout виден.
func TestSignOutWithoutToken(t *testing.T) {
	e := &fakeEngine{box: flow.Box{Name: "Demo"}, hasBox: true, forgetErr: &flow.Error{Kind: flow.KindNoInternet}}
	cab := &fakeCabinet{}
	c, _, _ := newAccount(e, cab, &apptoken.Memory{})
	c.SignOut(context.Background())
	st := c.State()
	if len(cab.calls) != 0 || e.count("Forget") != 1 || st.Screen != ScreenError || st.ErrorOp != OpForget {
		t.Fatalf("%+v %v", st, cab.calls)
	}
}

func TestDeleteAccount(t *testing.T) {
	// 200 и 401 (сразу после отправленного удаления) — «Аккаунт удалён» и выход.
	for _, delErr := range []error{nil, cerr(cabinetapi.KindUnauthorized)} {
		e := &fakeEngine{box: flow.Box{Name: "Acme"}, hasBox: true}
		tok := &apptoken.Memory{Token: testToken, Has: true}
		cab := &fakeCabinet{deleteErr: delErr}
		c, _, _ := newAccount(e, cab, tok)
		c.DeleteAccount(context.Background())
		st := c.State()
		if st.Screen != ScreenAccountDeleted || tok.Has || e.count("ForgetRevoked") != 1 || e.count("Forget") != 0 ||
			len(cab.calls) != 1 || cab.tokens[0] != testToken {
			t.Fatalf("%v: %+v %v", delErr, st, cab.calls)
		}
		c.Dismiss()
		if st := c.State(); st.Screen != ScreenNoBox {
			t.Fatalf("после «Закрыть»: %s", st.Screen)
		}
	}
}

func TestDeleteAccountRefused(t *testing.T) {
	e := &fakeEngine{box: flow.Box{Name: "Acme"}, hasBox: true}
	tok := &apptoken.Memory{Token: testToken, Has: true}
	cab := &fakeCabinet{deleteErr: &cabinetapi.Error{Kind: cabinetapi.KindLastOwner, Status: 409, Support: "help@example.com"}}
	c, _, _ := newAccount(e, cab, tok)
	c.DeleteAccount(context.Background())
	st := c.State()
	if st.Screen != ScreenError || st.ErrorOp != OpDeleteAccount || st.ErrorKind != "LastOwner" ||
		st.Support != "help@example.com" || !tok.Has || e.count("Forget") != 0 {
		t.Fatalf("%+v", st)
	}
	c.Dismiss()
	if c.State().Support != "" {
		t.Fatal("адрес поддержки остался")
	}
	cab.deleteErr = cerr(cabinetapi.KindNetwork)
	c.DeleteAccount(context.Background())
	if st := c.State(); st.ErrorOp != OpDeleteAccount || st.ErrorKind != "Network" || !tok.Has || len(cab.calls) != 2 {
		t.Fatalf("%+v %v", st, cab.calls)
	}
	// Без токена — в Кабинет не идём (окно откроет веб-страницу).
	_ = tok.Clear()
	c.Dismiss()
	c.DeleteAccount(context.Background())
	if len(cab.calls) != 2 {
		t.Fatalf("без токена: %v", cab.calls)
	}
}

// Неподписанная ссылка из ОС — экран «не от JetBox», Кабинет и служба не тронуты.
func TestUnsignedLinkDoesNotTouchToken(t *testing.T) {
	e := &fakeEngine{box: flow.Box{Name: "Acme"}, hasBox: true}
	tok := &apptoken.Memory{Token: testToken, Has: true}
	c, _, _ := newAccount(e, &fakeCabinet{}, tok)
	c.OnLink(context.Background(), "jetbox://connect#k="+key+"&m=https%3A%2F%2Fnetbird.jet-net.net")
	if st := c.State(); st.ErrorKind != "LinkUnsigned" || !tok.Has || len(e.calls) != 0 {
		t.Fatalf("%+v %v", st, e.calls)
	}
}

func sprintf(f string, a ...any) string { return fmt.Sprintf(f, a...) }

// Живая проверка 26.11 (ВМ 908): отзыв через выход коробки обрывал свой же ответ. Теперь при
// включённой защите туннель опускается ДО запроса в Кабинет и поднимается обратно при отказе.
func TestCabinetRequestsGoWithTunnelDown(t *testing.T) {
	for _, op := range []string{"signOut", "delete"} {
		for _, fail := range []bool{false, true} {
			e := &fakeEngine{box: flow.Box{Name: "Acme"}, hasBox: true}
			tok := &apptoken.Memory{Token: testToken, Has: true}
			cab := &fakeCabinet{}
			if fail {
				cab.revokeErr, cab.deleteErr = cerr(cabinetapi.KindNetwork), cerr(cabinetapi.KindNetwork)
			}
			c, _ := newCtlOpts(e, &fakeStatus{st: connected()}, Options{Cabinet: cab, Tokens: tok})
			c.Init(context.Background())
			e.calls = nil
			if op == "signOut" {
				c.SignOut(context.Background())
			} else {
				c.DeleteAccount(context.Background())
			}
			if e.count("Disconnect") != 1 {
				t.Fatalf("%s fail=%v: туннель не опущен до запроса: %v", op, fail, e.calls)
			}
			if got := e.count("Reconnect"); (fail && got != 1) || (!fail && got != 0) {
				t.Fatalf("%s fail=%v: Reconnect=%d %v", op, fail, got, e.calls)
			}
		}
	}
}

// Токен есть, но не прочитать (запертая связка ключей macOS, DPAPI): «Выйти» и «Удалить
// аккаунт» не уходят молча в локальный выход и не стирают токен — экран ошибки, Кабинет не зовём.
func TestTokenUnreadableNoSilentLocalExit(t *testing.T) {
	for _, op := range []string{OpSignOut, OpDeleteAccount} {
		e := &fakeEngine{box: flow.Box{Name: "Acme"}, hasBox: true}
		tok := &apptoken.Memory{Token: testToken, Has: true, LoadErr: errors.New("keychain locked")}
		cab := &fakeCabinet{}
		c, _, _ := newAccount(e, cab, tok)
		if op == OpSignOut {
			c.SignOut(context.Background())
		} else {
			c.DeleteAccount(context.Background())
		}
		st := c.State()
		if st.Screen != ScreenError || st.ErrorOp != op || st.ErrorKind != "TokenUnreadable" || st.Busy {
			t.Fatalf("%s: %+v", op, st)
		}
		if e.count("Forget") != 0 || len(cab.calls) != 0 || !tok.Has {
			t.Fatalf("%s: локальный выход или стирание токена: forget=%d calls=%v has=%v", op, e.count("Forget"), cab.calls, tok.Has)
		}
	}
}
