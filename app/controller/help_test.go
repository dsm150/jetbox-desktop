package controller

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/netbirdio/netbird/client/proto"

	"github.com/dsm150/jetbox-desktop/core/apptoken"
	"github.com/dsm150/jetbox-desktop/core/cabinetapi"
	"github.com/dsm150/jetbox-desktop/core/flow"
)

type helpRig struct {
	c      *Controller
	cab    *fakeCabinet
	mails  []string
	mailOK error
}

func newHelp(t *testing.T, cab *fakeCabinet, tok *apptoken.Memory) *helpRig {
	t.Helper()
	r := &helpRig{cab: cab}
	clk := &clock{t: time.Unix(1793000000, 0)}
	o := Options{Tokens: tok, Now: clk.Now, Help: HelpOptions{
		Subject: "JetBox: Windows 1.0.8 (18)", Version: "1.0.8 (18)",
		Diagnostics: func(s State) string { return "service: " + s.Panel.ServiceState + "\n" },
		OpenMail: func(u string) error {
			r.mails = append(r.mails, u)
			return r.mailOK
		},
	}}
	if cab != nil {
		o.Cabinet = cab
	}
	r.c, _ = newCtlOpts(&fakeEngine{}, &fakeStatus{st: &proto.StatusResponse{Status: "Idle"}}, o)
	r.c.Init(context.Background())
	return r
}

func (r *helpRig) mailBody(t *testing.T) string {
	t.Helper()
	if len(r.mails) != 1 {
		t.Fatalf("писем %d", len(r.mails))
	}
	u, err := url.Parse(r.mails[0])
	if err != nil || !ValidSupportAddress(u.Opaque) || u.Query().Get("subject") != "JetBox: Windows 1.0.8 (18)" {
		t.Fatalf("mailto %q %v", r.mails[0], err)
	}
	return u.Query().Get("body")
}

func TestHelpOpenPreviewClose(t *testing.T) {
	r := newHelp(t, nil, &apptoken.Memory{})
	r.c.OpenHelp(context.Background())
	st := r.c.State()
	if !st.Help.Open || st.Help.Diagnostics != "service: Idle\n" || st.Help.Address != SupportAddress || st.Screen != ScreenNoBox {
		t.Fatalf("%+v", st.Help)
	}
	r.c.CloseHelp()
	if r.c.State().Help.Open {
		t.Fatal("не закрылся")
	}
}

func TestHelpWithTokenGoesToCabinet(t *testing.T) {
	cab := &fakeCabinet{supportReply: cabinetapi.SupportReply{Promise: "Ответим в течение часа"}}
	r := newHelp(t, cab, &apptoken.Memory{Has: true, Token: testToken})
	r.c.OpenHelp(context.Background())
	r.c.SendHelp(context.Background(), "  нет интернета ", true)
	st := r.c.State().Help
	if !st.Sent || st.Promise != "Ответим в течение часа" || st.Sending || st.Mail {
		t.Fatalf("%+v", st)
	}
	if len(cab.supportReqs) != 1 || cab.tokens[0] != testToken {
		t.Fatalf("%v", cab.calls)
	}
	q := cab.supportReqs[0]
	if q.Message != "нет интернета" || q.Diagnostics != "service: Idle\n" || q.Version != "1.0.8 (18)" {
		t.Fatalf("%+v", q)
	}
	if len(r.mails) != 0 {
		t.Fatal("письмо при удаче")
	}
}

func TestHelpWithoutDiagnostics(t *testing.T) {
	cab := &fakeCabinet{}
	r := newHelp(t, cab, &apptoken.Memory{Has: true, Token: testToken})
	r.c.OpenHelp(context.Background())
	r.c.SendHelp(context.Background(), "вопрос", false)
	if cab.supportReqs[0].Diagnostics != "" {
		t.Fatal("диагностика ушла при выключенном переключателе")
	}
}

func TestHelpFallsBackToMail(t *testing.T) {
	for name, err := range map[string]error{
		"401":  cerr(cabinetapi.KindUnauthorized),
		"502":  cerr(cabinetapi.KindUnavailable),
		"сеть": &cabinetapi.Error{Kind: cabinetapi.KindNetwork, Net: "timeout"},
		"иное": errors.New("x"),
	} {
		cab := &fakeCabinet{supportErr: err}
		r := newHelp(t, cab, &apptoken.Memory{Has: true, Token: testToken})
		r.c.OpenHelp(context.Background())
		r.c.SendHelp(context.Background(), "нет интернета", true)
		st := r.c.State().Help
		if !st.Mail || st.MailFailed || st.Sent || st.Error != "" {
			t.Fatalf("%s: %+v", name, st)
		}
		if body := r.mailBody(t); body != "нет интернета\n\n---\nservice: Idle\n" {
			t.Fatalf("%s: body %q", name, body)
		}
		if strings.Contains(r.mails[0], testToken) {
			t.Fatal("токен в письме")
		}
	}
}

func TestHelpNoTokenMailOnly(t *testing.T) {
	cab := &fakeCabinet{}
	r := newHelp(t, cab, &apptoken.Memory{})
	r.c.OpenHelp(context.Background())
	r.c.SendHelp(context.Background(), "вопрос", true)
	if len(cab.calls) != 0 || !r.c.State().Help.Mail {
		t.Fatalf("Кабинет без токена: %v", cab.calls)
	}
	r.mailBody(t)
}

func TestHelpTokenUnreadableMail(t *testing.T) {
	cab := &fakeCabinet{}
	r := newHelp(t, cab, &apptoken.Memory{LoadErr: errors.New("dpapi")})
	r.c.OpenHelp(context.Background())
	r.c.SendHelp(context.Background(), "вопрос", true)
	if len(cab.calls) != 0 || !r.c.State().Help.Mail {
		t.Fatalf("%v %+v", cab.calls, r.c.State().Help)
	}
}

func TestHelpMailFailed(t *testing.T) {
	r := newHelp(t, nil, &apptoken.Memory{})
	r.mailOK = errors.New("no handler")
	r.c.OpenHelp(context.Background())
	r.c.SendHelp(context.Background(), "вопрос", true)
	if st := r.c.State().Help; !st.Mail || !st.MailFailed {
		t.Fatalf("%+v", st)
	}
}

func TestHelpRateLimitedAndTooLong(t *testing.T) {
	cab := &fakeCabinet{supportErr: &cabinetapi.Error{Kind: cabinetapi.KindTooMany, Status: 429, RetryAfter: 30}}
	r := newHelp(t, cab, &apptoken.Memory{Has: true, Token: testToken})
	r.c.OpenHelp(context.Background())
	r.c.SendHelp(context.Background(), "вопрос", true)
	st := r.c.State().Help
	if st.Error != HelpErrRateLimited || st.RetryAt != 1793000030 || st.Mail || len(r.mails) != 0 {
		t.Fatalf("%+v", st)
	}
	cab.supportErr = cerr(cabinetapi.KindTooLong)
	r.c.SendHelp(context.Background(), "вопрос", true)
	if st := r.c.State().Help; st.Error != HelpErrTooLong || st.RetryAt != 0 || len(r.mails) != 0 {
		t.Fatalf("%+v", st)
	}
}

func TestHelpEmptyMessageAndClosed(t *testing.T) {
	cab := &fakeCabinet{}
	r := newHelp(t, cab, &apptoken.Memory{Has: true, Token: testToken})
	r.c.SendHelp(context.Background(), "вопрос", true) // экран закрыт — ничего
	r.c.OpenHelp(context.Background())
	r.c.SendHelp(context.Background(), "   ", true)
	if st := r.c.State().Help; st.Error != HelpErrEmpty || len(cab.calls) != 0 || len(r.mails) != 0 {
		t.Fatalf("%+v %v", st, cab.calls)
	}
}

// Маска почты сохраняется с токеном входа по коду и видна, только пока токен есть.
func TestEmailMaskSavedWithToken(t *testing.T) {
	e := &fakeEngine{res: flow.Result{ExitID: "sv-acme-exit"}}
	cab := &fakeCabinet{verify: cabinetapi.Login{ConnectURL: verifyLink, AppToken: testToken}}
	mask := &MemoryText{}
	c, _ := newCtlOpts(e, &fakeStatus{st: &proto.StatusResponse{Status: "NeedsLogin"}}, Options{
		Cabinet: cab, Tokens: &apptoken.Memory{}, EmailMask: mask,
	})
	c.Init(context.Background())
	if c.EmailMask() != "" {
		t.Fatal("маска до входа")
	}
	c.LoginStart()
	c.LoginEmail(context.Background(), testEmail)
	c.LoginCode(context.Background(), testCode)
	c.Connect(context.Background())
	if got := c.EmailMask(); got != "iv***@example.com" || mask.Load() != got {
		t.Fatalf("маска %q", got)
	}
	if strings.Contains(mask.Load(), "ivan@") {
		t.Fatal("полный адрес сохранён")
	}
}

// support_email из любого ответа Кабинета запоминается и идёт в письмо; кривой адрес — нет.
func TestHelpRemembersSupportEmail(t *testing.T) {
	store := &MemoryText{}
	cab := &fakeCabinet{supportErr: &cabinetapi.Error{Kind: cabinetapi.KindUnauthorized, Status: 401, Support: "support@example.org"}}
	r := newHelp(t, cab, &apptoken.Memory{Has: true, Token: testToken})
	r.c.supportEmail = store
	r.c.OpenHelp(context.Background())
	if r.c.State().Help.Address != SupportAddress {
		t.Fatal("адрес по умолчанию")
	}
	r.c.SendHelp(context.Background(), "вопрос", false)
	if store.Load() != "support@example.org" || r.c.State().Help.Address != "support@example.org" {
		t.Fatalf("%q %+v", store.Load(), r.c.State().Help)
	}
	if u, _ := url.Parse(r.mails[0]); u.Opaque != "support@example.org" {
		t.Fatalf("письмо на %q", u.Opaque)
	}
	r.c.CloseHelp()
	r.c.OpenHelp(context.Background())
	if r.c.State().Help.Address != "support@example.org" {
		t.Fatal("адрес не запомнен")
	}
	cab.supportErr = &cabinetapi.Error{Kind: cabinetapi.KindTooMany, Status: 429, Support: "evil@x.ru?cc=a@b.ru"}
	r.c.SendHelp(context.Background(), "вопрос", false)
	if store.Load() != "support@example.org" {
		t.Fatal("принят кривой адрес")
	}
	cab.supportErr, cab.supportReply = nil, cabinetapi.SupportReply{SupportEmail: "help2@jet-net.net"}
	r.c.CloseHelp()
	r.c.OpenHelp(context.Background())
	r.c.SendHelp(context.Background(), "вопрос", false)
	if store.Load() != "help2@jet-net.net" {
		t.Fatalf("200: %q", store.Load())
	}
}
