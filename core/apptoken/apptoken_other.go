//go:build !windows

package apptoken

import (
	"os"
	"path/filepath"
)

// New — на macOS (и прочих) токен пока не хранится: Keychain — задача сессии macOS.
func New(string) Store { return unsupported{} }

// Dir — каталог токена (на этих ОС не используется).
func Dir() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = "."
	}
	return filepath.Join(dir, "JetBox")
}
