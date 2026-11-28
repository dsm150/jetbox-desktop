package main

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/dsm150/jetbox-desktop/app/controller"
	"github.com/dsm150/jetbox-desktop/core/flow"
	"github.com/dsm150/jetbox-desktop/core/support"
)

// build — номер сборки: -ldflags "-X main.build=18" (app/build.sh).
var build = "0"

// productVersion — «1.0.8 (18)», как в Кабинете и в теме письма.
func productVersion() string { return version + " (" + build + ")" }

// platformName — поле platform Кабинета и имя ОС в теме письма.
func platformName() (api, human string) {
	if runtime.GOOS == "darwin" {
		return "macos", "Mac"
	}
	return "windows", "Windows"
}

// helpOptions — «Помощь»: диагностика по §2.3 спеки, тема письма, почтовая программа.
func helpOptions(ctl func() *controller.Controller, box func() (flow.Box, bool, error), openMail func(string) error) controller.HelpOptions {
	api, human := platformName()
	return controller.HelpOptions{
		Subject:  "JetBox: " + human + " " + productVersion(),
		Version:  productVersion(),
		OpenMail: openMail,
		Diagnostics: func(s controller.State) string {
			mgmt := ""
			if b, has, _ := box(); has {
				if u, err := url.Parse(b.ManagementURL); err == nil {
					mgmt = u.Hostname()
				}
			}
			d := support.Diag{
				Platform: api, Version: productVersion(), OS: osVersion(), Lang: s.Lang,
				Login: loginKind(s), HasToken: s.HasAppToken,
				Tunnel: s.Panel.ServiceState, Protected: s.Panel.Connected, HomeMs: s.Panel.HomeMs,
				Relayed: s.Panel.Relayed, Exit: s.Panel.Exit, NoExit: s.NoExit || s.Panel.NoExit,
				DNS: s.Panel.DNS,
				Log: support.Tail(filepath.Join(settingsDir(), logName), support.LogLines, mgmt),
			}
			if c := ctl(); c != nil {
				d.EmailMask = c.EmailMask()
			}
			if s.Panel.SinceUnix > 0 {
				d.Since = time.Unix(s.Panel.SinceUnix, 0)
			}
			return d.Text(time.Now())
		},
	}
}

func loginKind(s controller.State) string {
	switch {
	case s.HasAppToken:
		return "email"
	case s.BoxName != "" || s.Host != "":
		return "link"
	}
	return "none"
}

// textFile — одна строка в JSON-файле настроек {"<key>": "…"}: маска почты входа
// (account.json, полного адреса нет), адрес поддержки из ответа Кабинета (support.json).
type textFile struct{ path, key string }

func newTextFile(dir, name, key string) *textFile {
	return &textFile{path: filepath.Join(dir, name), key: key}
}

func (m *textFile) Load() string {
	raw, err := os.ReadFile(m.path)
	if err != nil {
		return ""
	}
	var a map[string]string
	if json.Unmarshal(raw, &a) != nil {
		return ""
	}
	return strings.TrimSpace(a[m.key])
}

func (m *textFile) Save(v string) error {
	raw, _ := json.Marshal(map[string]string{m.key: v})
	if err := os.MkdirAll(filepath.Dir(m.path), 0o700); err != nil {
		return err
	}
	tmp := m.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, m.path)
}
