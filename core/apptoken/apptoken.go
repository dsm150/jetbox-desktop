// Package apptoken — токен приложения (`app_token` из ответа login/verify Кабинета) на диске,
// зашифрованный на пользователя ОС.
//
// Токен нужен для «Выйти» (device/revoke) и «Удалить аккаунт» (account/delete). Он привязан
// к подключению: новое подключение ссылкой без токена его стирает (решает вызывающий,
// app/controller). В журнал не пишется, в box.json не кладётся.
//
//   - Windows — DPAPI (CryptProtectData, ключ пользователя, без LOCAL_MACHINE) в файле
//     %LOCALAPPDATA%\JetBox\app-token.bin (Dir): прочитать его может только этот пользователь
//     Windows, и в домене с перемещаемым профилем токен не переезжает на другой компьютер
//     (Roaming переезжает). Ограничение box.json — docs/ACCOUNT-LOGIN.md.
//   - macOS — пока не поддерживается (Unsupported): Keychain доделает сессия macOS. Без токена
//     «Выйти» — только на этом компьютере, «Удалить аккаунт» — веб-страница Кабинета.
package apptoken

import (
	"errors"
	"os"
	"path/filepath"
)

// FileName — имя файла токена в каталоге настроек.
const FileName = "app-token.bin"

// ErrUnsupported — на этой ОС токен не хранится.
var ErrUnsupported = errors.New("apptoken: хранение токена на этой ОС не поддерживается")

// Store — хранилище токена.
type Store interface {
	// Load — токен; ok=false — токена нет (или он не читается — тогда и err).
	Load() (token string, ok bool, err error)
	// Save — записать токен (заменяет прежний).
	Save(token string) error
	// Clear — стереть токен; нет файла — не ошибка.
	Clear() error
}

// sealer — шифрование для файла (DPAPI на Windows; в тестах — подставное).
type sealer interface {
	seal([]byte) ([]byte, error)
	open([]byte) ([]byte, error)
}

// fileStore — токен в файле, зашифрованный sealer.
type fileStore struct {
	path string
	s    sealer
}

func (f *fileStore) Load() (string, bool, error) {
	raw, err := os.ReadFile(f.path)
	if errors.Is(err, os.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	plain, err := f.s.open(raw)
	if err != nil || len(plain) == 0 {
		// Чужой пользователь, перенесённый профиль, порча — токена считай нет.
		return "", false, errors.New("apptoken: токен не расшифровать")
	}
	return string(plain), true, nil
}

func (f *fileStore) Save(token string) error {
	if token == "" {
		return f.Clear()
	}
	sealed, err := f.s.seal([]byte(token))
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(f.path), 0o700); err != nil {
		return err
	}
	tmp := f.path + ".tmp"
	if err := os.WriteFile(tmp, sealed, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, f.path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func (f *fileStore) Clear() error {
	err := os.Remove(f.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// unsupported — ОС без хранилища: токена нет никогда.
type unsupported struct{}

func (unsupported) Load() (string, bool, error) { return "", false, nil }
func (unsupported) Save(string) error           { return ErrUnsupported }
func (unsupported) Clear() error                { return nil }

// Memory — токен в памяти (тесты контроллера).
type Memory struct {
	Token   string
	Has     bool
	SaveErr error
	LoadErr error // ответ Load (запертая связка ключей, DPAPI не расшифровал)
}

func (m *Memory) Load() (string, bool, error) {
	if m.LoadErr != nil {
		return "", false, m.LoadErr
	}
	return m.Token, m.Has, nil
}
func (m *Memory) Save(t string) error {
	if m.SaveErr != nil {
		return m.SaveErr
	}
	m.Token, m.Has = t, t != ""
	return nil
}
func (m *Memory) Clear() error { m.Token, m.Has = "", false; return nil }
