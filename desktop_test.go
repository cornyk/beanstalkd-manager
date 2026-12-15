package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/cornyk/beanstalkd-manager/internal/config"
	"github.com/cornyk/beanstalkd-manager/internal/i18n"
)

// desktop records what the app does on the desktop, and answers file dialogs.
type desktop struct {
	path    string // the answer of every file dialog; "" means cancelled
	err     error  // the error of dialogs, the clipboard and starting programs
	offered string // default file name of the last save dialog

	mu        sync.Mutex
	clipboard string
	title     string
	started   []string
	events    []event
}

type event struct {
	name string
	data any
}

// fakeDesktop replaces the calls in desktop.go until the test ends.
func fakeDesktop(t *testing.T) *desktop {
	d := &desktop{}
	old := []any{clipboardSetText, eventsEmit, saveFileDialog, windowSetTitle, startCommand, openFileDialog}
	t.Cleanup(func() {
		clipboardSetText = old[0].(func(context.Context, string) error)
		eventsEmit = old[1].(func(context.Context, string, ...interface{}))
		saveFileDialog = old[2].(func(context.Context, runtime.SaveDialogOptions) (string, error))
		windowSetTitle = old[3].(func(context.Context, string))
		startCommand = old[4].(func(*exec.Cmd) error)
		openFileDialog = old[5].(func(context.Context, runtime.OpenDialogOptions) (string, error))
	})
	clipboardSetText = func(_ context.Context, s string) error {
		if d.err == nil {
			d.clipboard = s
		}
		return d.err
	}
	eventsEmit = func(_ context.Context, name string, data ...interface{}) {
		d.mu.Lock()
		defer d.mu.Unlock()
		d.events = append(d.events, event{name, data[0]})
	}
	saveFileDialog = func(_ context.Context, o runtime.SaveDialogOptions) (string, error) {
		d.offered = o.DefaultFilename
		return d.path, d.err
	}
	windowSetTitle = func(_ context.Context, s string) { d.title = s }
	startCommand = func(c *exec.Cmd) error { d.started = c.Args; return d.err }
	openFileDialog = func(context.Context, runtime.OpenDialogOptions) (string, error) { return d.path, d.err }
	return d
}

func inEnglish(t *testing.T) {
	i18n.Set("en")
	t.Cleanup(func() { i18n.Set("zh-CN") })
}

func TestSettings(t *testing.T) {
	d := fakeDesktop(t)
	inEnglish(t)
	dir := filepath.Join(t.TempDir(), "new", "dir")
	t.Setenv(config.EnvConfigPath, filepath.Join(dir, "config.yaml"))
	a := NewApp()
	if s := a.GetSettings(); s.Theme != "auto" || s.Language != "" {
		t.Fatalf("defaults: %+v", s)
	}
	a.ApplyLanguage("en") // before start-up there is no window
	if d.title != "" {
		t.Fatal("the window title was set before the window exists")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a.startup(ctx)

	s, err := a.SaveSettings(Settings{Theme: "dark", Language: "zh_TW"}, "en-US")
	if err != nil || s.Theme != "dark" || s.Language != "zh-TW" || i18n.Current() != "zh-TW" {
		t.Fatalf("SaveSettings: %+v, %v, language %s", s, err, i18n.Current())
	}
	if got := a.GetSettings(); got != s {
		t.Fatalf("saved %+v, read %+v", s, got)
	}
	if d.title != i18n.T("app.title") {
		t.Fatalf("window title %q", d.title)
	}
	// "Follow the system" stores no language and uses the one of the system.
	if s, err = a.SaveSettings(Settings{Theme: "pink"}, "en-US"); err != nil || s.Theme != "auto" || s.Language != "" || i18n.Current() != "en" {
		t.Fatalf("follow the system: %+v, %v, language %s", s, err, i18n.Current())
	}

	// A damaged file falls back to the defaults.
	os.WriteFile(filepath.Join(dir, "settings.json"), []byte("{oops"), 0o600)
	if s := a.GetSettings(); s.Theme != "auto" {
		t.Fatalf("damaged settings: %+v", s)
	}
	// Failing to save is reported, with the settings still applied.
	os.Remove(filepath.Join(dir, "settings.json"))
	os.Mkdir(filepath.Join(dir, "settings.json"), 0o700)
	if s, err := a.SaveSettings(Settings{Theme: "light"}, "en"); err == nil || s.Theme != "light" {
		t.Fatalf("settings.json is a folder: %+v, %v", s, err)
	}
	file := filepath.Join(t.TempDir(), "file")
	os.WriteFile(file, nil, 0o600)
	t.Setenv(config.EnvConfigPath, filepath.Join(file, "config.yaml"))
	if _, err := a.SaveSettings(Settings{}, "en"); err == nil {
		t.Fatal("the config folder cannot be created: want an error")
	}
	// Without any config folder preferences are simply not kept.
	t.Setenv(config.EnvConfigPath, "")
	t.Setenv("HOME", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	if _, err := a.SaveSettings(Settings{}, "en"); err != nil {
		t.Fatal(err)
	}
	if st := a.LoadConfig(); st.Error == "" {
		t.Fatal("no config folder: want an error")
	}
}

// First start: a template is written, opened in the editor, and broken files
// are reported without losing anything.
func TestConfigFile(t *testing.T) {
	d := fakeDesktop(t)
	inEnglish(t)
	dir := t.TempDir()
	p := filepath.Join(dir, "sub", "config.yaml")
	t.Setenv(config.EnvConfigPath, p)
	a := NewApp()
	a.startup(context.Background())

	// Nothing works before LoadConfig.
	if err := a.OpenConfig(); err == nil {
		t.Fatal("OpenConfig before LoadConfig")
	}
	if _, err := a.GetConnection("x"); err == nil {
		t.Fatal("GetConnection before LoadConfig")
	}
	if _, err := a.SaveConnection("", config.Form{}); err == nil {
		t.Fatal("SaveConnection before LoadConfig")
	}
	if _, err := a.DeleteConnection("x"); err == nil {
		t.Fatal("DeleteConnection before LoadConfig")
	}
	if _, err := a.TestConnection(config.Form{}); err == nil {
		t.Fatal("TestConnection before LoadConfig")
	}

	st := a.LoadConfig()
	if st.Error != "" || !st.Created || st.ConfigPath != p || st.Connections == nil || len(st.Connections) != 0 {
		t.Fatalf("first start: %+v", st)
	}
	if st = a.LoadConfig(); st.Created {
		t.Fatal("created twice")
	}
	if err := a.OpenConfig(); err != nil || d.started[len(d.started)-1] != p {
		t.Fatalf("OpenConfig started %v, %v", d.started, err)
	}
	d.err = errors.New("no editor")
	if err := a.OpenConfig(); err == nil {
		t.Fatal("a missing editor must be reported")
	}
	d.err = nil

	if _, err := a.GetConnection("nope"); err == nil || !strings.Contains(err.Error(), "nope") {
		t.Fatalf("unknown connection: %v", err)
	}
	if _, err := a.SaveConnection("", config.Form{}); err == nil {
		t.Fatal("an empty form was saved")
	}
	if _, err := a.DeleteConnection("nope"); err == nil {
		t.Fatal("deleted an unknown connection")
	}
	if _, err := a.TestConnection(config.Form{}); err == nil {
		t.Fatal("tested an empty form")
	}

	os.WriteFile(p, []byte("connections: [oops"), 0o600)
	if st = a.LoadConfig(); st.Error == "" || st.ConfigPath != p {
		t.Fatalf("broken file: %+v", st)
	}
	if data, _ := os.ReadFile(p); string(data) != "connections: [oops" {
		t.Fatal("a broken file was changed")
	}
	os.WriteFile(filepath.Join(dir, "file"), nil, 0o600)
	t.Setenv(config.EnvConfigPath, filepath.Join(dir, "file", "config.yaml"))
	if st = a.LoadConfig(); st.Error == "" {
		t.Fatal("the config folder cannot be created: want an error")
	}
}

// The real startCommand does not wait for the program.
func TestStartCommand(t *testing.T) {
	if err := startCommand(exec.Command("sleep", "0")); err != nil {
		t.Fatal(err)
	}
	if err := startCommand(exec.Command("/no/such/program")); err == nil {
		t.Fatal("want an error")
	}
}
