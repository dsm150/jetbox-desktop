//go:build !windows && !darwin

package apptoken

import (
	"os"
	"path/filepath"
)

// New — на этих ОС токен не хранится.
func New(string) Store { return unsupported{} }

// Dir — каталог токена (на этих ОС не используется).
func Dir() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = "."
	}
	return filepath.Join(dir, "JetBox")
}
