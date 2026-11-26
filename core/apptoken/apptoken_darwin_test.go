//go:build darwin

package apptoken

import (
	"fmt"
	"os"
	"testing"
)

// Настоящая связка ключей входа: отдельная служба на прогон, в конце стирается. Без связки (CI без
// сеанса пользователя) — пропуск.
func TestKeychainRoundTrip(t *testing.T) {
	if os.Getenv("JETBOX_SKIP_KEYCHAIN") != "" {
		t.Skip("JETBOX_SKIP_KEYCHAIN")
	}
	k := &keychain{service: fmt.Sprintf("%s.test-%d", KeychainService, os.Getpid()), account: KeychainAccount}
	t.Cleanup(func() { _ = k.Clear() })
	if _, ok, err := k.Load(); ok || err != nil {
		t.Fatalf("пусто: ok=%v err=%v", ok, err)
	}
	if err := k.Save("tok-1"); err != nil {
		t.Skipf("связка ключей недоступна: %v", err)
	}
	if v, ok, err := k.Load(); !ok || err != nil || v != "tok-1" {
		t.Fatalf("после записи: %q %v %v", v, ok, err)
	}
	if err := k.Save("tok-2"); err != nil {
		t.Fatal(err)
	}
	if v, _, _ := k.Load(); v != "tok-2" {
		t.Fatalf("замена: %q", v)
	}
	if err := k.Save(""); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := k.Load(); ok {
		t.Fatal("пустой токен стирает")
	}
	if err := k.Clear(); err != nil {
		t.Fatal("Clear без элемента — не ошибка:", err)
	}
}

func TestKeychainNewUsesFixedItem(t *testing.T) {
	k, ok := New("ignored").(*keychain)
	if !ok || k.service != KeychainService || k.account != KeychainAccount {
		t.Fatalf("%#v", New(""))
	}
}
