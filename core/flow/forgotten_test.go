package flow

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/dsm150/jetbox-desktop/core/exitpick"
)

// Живая проверка 26.11.2026: выход → перезапуск службы (Idle: в профиле ключи удалённого пира) →
// новая ссылка. Пир точно снят — первый вход в тот же профиль без вопроса «другой JetBox».

// afterSignOut — коробка была, выход прошёл (logoutErr — ответ Logout), служба перезапущена:
// статус Idle, выхода новой ссылки в её сетях нет.
func afterSignOut(t *testing.T, logoutErr error, revoked bool) (*fakeDaemon, *Flow, *Store) {
	t.Helper()
	d := &fakeDaemon{status: "Connected", nets: demoNets, mgmt: "https://netbird.jet-net.net:443", logoutErr: logoutErr}
	f, s := newFlow(t, d)
	_ = s.Save(Box{Identity: "netbird.jet-net.net|sv-old-exit|Старая", Name: "Старая", ManagementURL: "https://netbird.jet-net.net"})
	forget := f.Forget
	if revoked {
		forget = f.ForgetRevoked
	}
	_ = forget(context.Background())
	if _, ok, _ := s.Load(); ok {
		t.Fatal("коробка не забыта")
	}
	d.status, d.calls = "Idle", nil
	d.nets = []exitpick.Network{{ID: "other-exit", Range: "0.0.0.0/0"}}
	return d, f, s
}

// (а) Logout прошёл → без вопроса, Configure + Login в тот же профиль.
func TestForgottenPeerLogoutOKNoQuestion(t *testing.T) {
	d, f, s := afterSignOut(t, nil, false)
	if fg, ok := s.LoadForgotten(); !ok || fg.ID != "default" {
		t.Fatalf("запись о снятом пире: %+v %v", fg, ok)
	}
	if _, err := f.Connect(context.Background(), link(t, demoLink), Options{}, nil); err != nil {
		t.Fatal(err)
	}
	want := []string{"Status", "Configure https://netbird.jet-net.net JetBox", "Login https://netbird.jet-net.net", "Up"}
	if len(d.calls) < len(want) || !reflect.DeepEqual(d.calls[:len(want)], want) {
		t.Fatalf("calls %v", d.calls)
	}
	if d.activeID() != "default" || len(d.profiles) != 0 {
		t.Fatalf("новый профиль: активен %s, заведены %v", d.activeID(), d.profiles)
	}
	// (г) новая коробка записана — записи о снятом пире нет.
	if _, ok := s.LoadForgotten(); ok {
		t.Fatal("запись о снятом пире осталась после новой коробки")
	}
	if b, ok, _ := s.Load(); !ok || b.Name != "Demo" {
		t.Fatalf("коробка %+v", b)
	}
}

// (б) Кабинет отозвал устройство, Logout не прошёл → тоже без вопроса.
func TestForgottenPeerRevokedLogoutFailedNoQuestion(t *testing.T) {
	d, f, s := afterSignOut(t, errors.New("rpc error: management unreachable"), true)
	if _, ok := s.LoadForgotten(); !ok {
		t.Fatal("нет записи после отзыва Кабинетом")
	}
	if _, err := f.Connect(context.Background(), link(t, demoLink), Options{}, nil); err != nil {
		t.Fatal(err, d.calls)
	}
	if len(d.calls) < 2 || d.calls[1] != "Configure https://netbird.jet-net.net JetBox" {
		t.Fatalf("calls %v", d.calls)
	}
}

// (в) Выход только на компьютере, Logout не прошёл → старый пир жив: вопрос остаётся.
func TestForgottenPeerLocalLogoutFailedStillAsks(t *testing.T) {
	d, f, s := afterSignOut(t, errors.New("rpc error: management unreachable"), false)
	if _, ok := s.LoadForgotten(); ok {
		t.Fatal("запись без снятого пира")
	}
	_, err := f.Connect(context.Background(), link(t, demoLink), Options{}, nil)
	if KindOf(err) != KindOtherBox || !reflect.DeepEqual(d.calls, []string{"Status"}) {
		t.Fatalf("%v %v", err, d.calls)
	}
}

// Запись другого профиля (активен не он) — не действует; неудачный выход стирает прежнюю запись.
func TestForgottenOtherProfileIgnored(t *testing.T) {
	d, f, s := afterSignOut(t, nil, false)
	_ = s.SaveForgotten(Forgotten{ID: "jetbox-other"})
	_, err := f.Connect(context.Background(), link(t, demoLink), Options{}, nil)
	if KindOf(err) != KindOtherBox {
		t.Fatalf("%v %v", err, d.calls)
	}
	d.logoutErr = errors.New("offline")
	_ = f.Forget(context.Background())
	if _, ok := s.LoadForgotten(); ok {
		t.Fatal("неудачный выход оставил запись")
	}
}
