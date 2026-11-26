//go:build windows

package apptoken

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDirIsLocalAppData(t *testing.T) {
	local := os.Getenv("LOCALAPPDATA")
	if local == "" || !strings.EqualFold(Dir(), filepath.Join(local, "JetBox")) {
		t.Fatalf("Dir = %q, LOCALAPPDATA = %q", Dir(), local)
	}
}

// Настоящий DPAPI: туда и обратно, на диске — не открытым текстом.
func TestDPAPIRoundTrip(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	if err := s.Save(token); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, FileName))
	if bytes.Contains(raw, []byte(token)) {
		t.Fatal("токен открытым текстом")
	}
	if got, ok, err := s.Load(); !ok || err != nil || got != token {
		t.Fatal(ok, err)
	}
}
