//go:build windows

package apptoken

import (
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Dir — каталог токена: %LOCALAPPDATA%\JetBox (не Roaming: токен этого компьютера не должен
// переезжать с перемещаемым профилем).
func Dir() string {
	dir, err := os.UserCacheDir() // Windows: %LocalAppData%
	if err != nil || dir == "" {
		dir = os.Getenv("LOCALAPPDATA")
	}
	return filepath.Join(dir, "JetBox")
}

// New — DPAPI-хранилище в dir (Dir()).
func New(dir string) Store {
	return &fileStore{path: filepath.Join(dir, FileName), s: dpapi{}}
}

// entropy — дополнительная соль DPAPI: чужое приложение того же пользователя, зовущее
// CryptUnprotectData без неё, файл не расшифрует.
var entropy = []byte("JetBox app token v1")

type dpapi struct{}

func blob(b []byte) *windows.DataBlob {
	if len(b) == 0 {
		return &windows.DataBlob{}
	}
	return &windows.DataBlob{Size: uint32(len(b)), Data: &b[0]}
}

func takeBlob(out *windows.DataBlob) []byte {
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	if out.Data == nil || out.Size == 0 {
		return nil
	}
	return append([]byte(nil), unsafe.Slice(out.Data, out.Size)...)
}

func (dpapi) seal(plain []byte) ([]byte, error) {
	var out windows.DataBlob
	// Без CRYPTPROTECT_LOCAL_MACHINE — ключ пользователя (CurrentUser).
	if err := windows.CryptProtectData(blob(plain), nil, blob(entropy), 0, nil,
		windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return nil, err
	}
	return takeBlob(&out), nil
}

func (dpapi) open(sealed []byte) ([]byte, error) {
	var out windows.DataBlob
	if err := windows.CryptUnprotectData(blob(sealed), nil, blob(entropy), 0, nil,
		windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return nil, err
	}
	return takeBlob(&out), nil
}
