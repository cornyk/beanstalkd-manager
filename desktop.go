package main

import (
	"os/exec"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// The calls into the desktop. They only work inside a running Wails
// window, so tests replace them (see fakeDesktop in desktop_test.go).
var (
	clipboardSetText = runtime.ClipboardSetText
	eventsEmit       = runtime.EventsEmit
	openFileDialog   = runtime.OpenFileDialog
	saveFileDialog   = runtime.SaveFileDialog
	windowSetTitle   = runtime.WindowSetTitle
	// startCommand starts another program without waiting for it.
	startCommand = func(cmd *exec.Cmd) error {
		if err := cmd.Start(); err != nil {
			return err
		}
		go cmd.Wait() // reap the child process
		return nil
	}
)
