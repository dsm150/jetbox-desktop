package main

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/dsm150/jetbox-desktop/app/controller"
)

func TestTextFile(t *testing.T) {
	m := newTextFile(t.TempDir(), "account.json", "email_mask")
	if m.Load() != "" {
		t.Fatal("пустой файл")
	}
	if err := m.Save("iv***@example.com"); err != nil {
		t.Fatal(err)
	}
	if m.Load() != "iv***@example.com" {
		t.Fatalf("%q", m.Load())
	}
	// Права 0600 — только POSIX: на Windows Go отдаёт 0666 (там доступ — ACL профиля).
	if fi, err := os.Stat(m.path); err != nil || (runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600) {
		t.Fatalf("%v %v", fi, err)
	}
	_ = os.WriteFile(filepath.Join(filepath.Dir(m.path), "account.json"), []byte("{"), 0o600)
	if m.Load() != "" {
		t.Fatal("битый файл")
	}
}

func TestLoginKind(t *testing.T) {
	for want, s := range map[string]controller.State{
		"email": {HasAppToken: true, BoxName: "x"}, "link": {BoxName: "x"}, "none": {},
	} {
		if got := loginKind(s); got != want {
			t.Errorf("%+v: %q", s, got)
		}
	}
}
