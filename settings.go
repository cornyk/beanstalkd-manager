package main

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/cornyk/beanstalkd-manager/internal/config"
	"github.com/cornyk/beanstalkd-manager/internal/i18n"
)

// Settings are UI preferences, stored as settings.json next to the config file.
type Settings struct {
	Theme    string `json:"theme"`    // auto | light | dark
	Language string `json:"language"` // zh-CN | zh-TW | en; empty follows the system
}

// settingsPath does not depend on LoadConfig: the language must be known
// before the config template is created.
func (a *App) settingsPath() string {
	p, err := config.DefaultPath()
	if err != nil {
		return ""
	}
	return filepath.Join(filepath.Dir(p), "settings.json")
}

func normalizeSettings(s Settings) Settings {
	switch s.Theme {
	case "light", "dark":
	default:
		s.Theme = "auto"
	}
	s.Language = i18n.Normalize(s.Language)
	return s
}

// GetSettings returns the saved preferences, or defaults if none are saved.
func (a *App) GetSettings() Settings {
	s := Settings{}
	if p := a.settingsPath(); p != "" {
		if data, err := os.ReadFile(p); err == nil {
			_ = json.Unmarshal(data, &s)
		}
	}
	return normalizeSettings(s)
}

// SaveSettings saves the preferences and switches the backend language.
// systemLang (from the webview) is used when Language is empty.
func (a *App) SaveSettings(s Settings, systemLang string) (Settings, error) {
	s = normalizeSettings(s)
	lang := s.Language
	if lang == "" {
		lang = i18n.Normalize(systemLang)
	}
	a.ApplyLanguage(lang)
	p := a.settingsPath()
	if p == "" {
		return s, nil
	}
	data, _ := json.MarshalIndent(s, "", "  ")
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return s, i18n.Errorf("cfg.settingsfail", err)
	}
	if err := os.WriteFile(p, data, 0o600); err != nil {
		return s, i18n.Errorf("cfg.settingsfail", err)
	}
	return s, nil
}

// ApplyLanguage switches the backend language and the window title.
// The frontend calls it on start-up, before LoadConfig.
func (a *App) ApplyLanguage(lang string) {
	i18n.Set(lang)
	if a.ctx != nil {
		runtime.WindowSetTitle(a.ctx, i18n.T("app.title"))
	}
}
