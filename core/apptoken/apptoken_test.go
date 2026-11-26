package apptoken

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

const token = "jbd_TEST-made-up-token" // выдуманный

// xor — подставное шифрование: проверяем логику файла, а не DPAPI.
type xor struct{ fail bool }

func (x xor) seal(b []byte) ([]byte, error) { return x.flip(b), nil }
func (x xor) open(b []byte) ([]byte, error) {
	if x.fail {
		return nil, errors.New("чужой ключ")
	}
	return x.flip(b), nil
}
func (xor) flip(b []byte) []byte {
	out := make([]byte, len(b))
	for i := range b {
		out[i] = b[i] ^ 0x5a
	}
	return out
}

func TestFileStore(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "JetBox")
	s := &fileStore{path: filepath.Join(dir, FileName), s: xor{}}
	if _, ok, err := s.Load(); ok || err != nil {
		t.Fatal(ok, err)
	}
	if err := s.Save(token); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(s.path)
	if bytes.Contains(raw, []byte(token)) {
		t.Fatal("токен на диске открытым текстом")
	}
	if fi, _ := os.Stat(s.path); runtime.GOOS != "windows" && fi.Mode().Perm()&0o077 != 0 {
		t.Fatalf("права %v", fi.Mode())
	}
	if got, ok, err := s.Load(); !ok || err != nil || got != token {
		t.Fatal(got, ok, err)
	}
	if err := s.Save(""); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.Load(); ok {
		t.Fatal("пустой Save не стёр")
	}
	_ = s.Save(token)
	if err := s.Clear(); err != nil {
		t.Fatal(err)
	}
	if err := s.Clear(); err != nil {
		t.Fatal("повторный Clear:", err)
	}
	if _, err := os.Stat(s.path); !os.IsNotExist(err) {
		t.Fatal("файл остался")
	}
}

// Файл, который не расшифровать (другой пользователь), — токена нет, ошибка без токена.
func TestFileStoreForeignFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	_ = (&fileStore{path: path, s: xor{}}).Save(token)
	_, ok, err := (&fileStore{path: path, s: xor{fail: true}}).Load()
	if ok || err == nil || bytes.Contains([]byte(err.Error()), []byte(token)) {
		t.Fatal(ok, err)
	}
}

func TestMemory(t *testing.T) {
	m := &Memory{}
	_ = m.Save(token)
	if got, ok, _ := m.Load(); !ok || got != token {
		t.Fatal(got)
	}
	_ = m.Clear()
	if _, ok, _ := m.Load(); ok {
		t.Fatal("не стёрт")
	}
}
