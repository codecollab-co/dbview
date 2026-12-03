//go:build desktop

package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/codecollab-co/dbview/core/task"
	"github.com/codecollab-co/dbview/internal/app"
)

// shell is the native part of the desktop app: the menu bar, the question about running tasks when the
// user quits, and the crash log. The web UI knows nothing about it except through key presses it already
// handles (src/state/commands.ts).
type shell struct {
	core  *app.App
	home  string
	log   *slog.Logger
	wails *application.App
	win   *application.WebviewWindow

	confirmed atomic.Bool // the user decided to quit (or nothing is running): do not ask again
	asking    atomic.Bool // the question is on screen
}

// ---- crash log ----

// crashLogPath is where Go panics and fatal runtime errors are written. Native crashes of the web view
// or the C layer go to ~/Library/Logs/DiagnosticReports instead.
func (s *shell) crashLogPath() string { return filepath.Join(s.home, "logs", "crash.log") }

func (s *shell) writeCrash(what, stack string) {
	f, err := os.OpenFile(s.crashLogPath(), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600) //nolint:gosec // inside the data folder
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	_, _ = fmt.Fprintf(f, "%s %s\n%s\n\n", time.Now().UTC().Format(time.RFC3339), what, stack)
}

// initCrashLog sends fatal runtime errors (concurrent map writes, out of memory) to crash.log; they cannot be recovered.
func (s *shell) initCrashLog() {
	f, err := os.OpenFile(s.crashLogPath(), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600) //nolint:gosec // inside the data folder
	if err != nil {
		s.log.Warn("no crash log", "err", err)
		return
	}
	if err := debug.SetCrashOutput(f, debug.CrashOptions{}); err != nil {
		s.log.Warn("no crash output", "err", err)
	}
}

// recoverToCrashLog records a panic on the main goroutine and lets it continue to crash (exit code 2).
func (s *shell) recoverToCrashLog() {
	if r := recover(); r != nil {
		s.log.Error("panic", "value", fmt.Sprint(r))
		s.writeCrash(fmt.Sprintf("panic: %v", r), string(debug.Stack()))
		panic(r)
	}
}

// panicHandler is for panics inside bound service calls, which Wails recovers: log, keep running.
func (s *shell) panicHandler(d *application.PanicDetails) {
	s.log.Error("panic in a service call", "err", d.Error)
	s.writeCrash(fmt.Sprintf("panic in a service call: %v", d.Error), d.StackTrace+"\n"+d.FullStackTrace)
}

// ---- quit with running tasks ----

// shouldQuit runs on the main thread inside applicationShouldTerminate, so it must not open a dialog itself.
// With tasks still running it refuses and asks from another goroutine; the answer calls Quit again.
func (s *shell) shouldQuit() bool {
	if s.confirmed.Load() {
		return true
	}
	return !s.askAboutTasks()
}

// askAboutTasks reports true when the question was (or already is) shown, which means: do not close now.
func (s *shell) askAboutTasks() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	active, err := s.core.Tasks.Active(ctx)
	if err != nil || len(active) == 0 {
		return false
	}
	if s.asking.CompareAndSwap(false, true) {
		go s.showQuitQuestion(active)
	}
	return true
}

func (s *shell) showQuitQuestion(active []task.Task) {
	names := make([]string, 0, 3)
	for i, t := range active {
		if i == 3 {
			names = append(names, fmt.Sprintf("and %d more", len(active)-3))
			break
		}
		names = append(names, t.Title)
	}
	finish := func(action task.QuitAction) {
		defer s.asking.Store(false)
		ctx := context.Background()
		if action == task.QuitWait { // may take long: the app stays open and usable meanwhile
			s.log.Info("quit: waiting for tasks to finish")
		}
		if err := s.core.Tasks.Quit(ctx, action); err != nil {
			s.log.Warn("quit: tasks", "action", string(action), "err", err)
		}
		s.confirmed.Store(true)
		s.wails.Quit()
	}
	d := s.wails.Dialog.Question().SetTitle("Tasks are still running").
		SetMessage(fmt.Sprintf("%d task(s) are running or queued: %s.\n\nPause keeps their progress so they can be resumed later.", len(active), strings.Join(names, ", ")))
	pause := d.AddButton("Pause Tasks and Quit").SetAsDefault()
	pause.OnClick(func() { finish(task.QuitPause) })
	d.AddButton("Wait for Tasks, then Quit").OnClick(func() { finish(task.QuitWait) })
	d.AddButton("Cancel Tasks and Quit").OnClick(func() { finish(task.QuitCancel) })
	d.AddButton("Keep DBView Open").SetAsCancel().OnClick(func() { s.asking.Store(false) })
	d.Show()
}

// ---- menu bar ----

// press sends a key press to the page so a menu item runs the UI command that owns the shortcut.
func (s *shell) press(key string, shift bool) {
	s.win.ExecJS(fmt.Sprintf(`window.dispatchEvent(new KeyboardEvent("keydown",{key:%q,metaKey:true,shiftKey:%t,bubbles:true}))`, key, shift))
}

// install builds the menu bar and hooks the window close button. Called once, after the window exists.
func (s *shell) install() {
	s.win.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		if !s.confirmed.Load() && s.askAboutTasks() {
			e.Cancel() // closing the last window quits, so ask first
		}
	})
	if runtime.GOOS != "darwin" {
		return // other systems keep the toolkit's default menu for now
	}
	m := application.NewMenu()

	appMenu := m.AddSubmenu("DBView")
	appMenu.AddRole(application.About)
	appMenu.AddSeparator()
	appMenu.Add("Settings…").SetAccelerator("cmdorctrl+,").OnClick(func(*application.Context) { s.press(",", false) })
	appMenu.AddSeparator()
	appMenu.AddRole(application.ServicesMenu)
	appMenu.AddSeparator()
	appMenu.AddRole(application.Hide)
	appMenu.AddRole(application.HideOthers)
	appMenu.AddRole(application.UnHide)
	appMenu.AddSeparator()
	appMenu.AddRole(application.Quit)

	file := m.AddSubmenu("File")
	file.Add("New Console").SetAccelerator("cmdorctrl+t").OnClick(func(*application.Context) { s.press("t", false) })
	file.Add("Close Tab").SetAccelerator("cmdorctrl+w").OnClick(func(*application.Context) { s.press("w", false) })
	file.AddSeparator()
	file.Add("Close Window").SetAccelerator("cmdorctrl+shift+w").OnClick(func(*application.Context) { s.win.Close() })

	m.AddRole(application.EditMenu) // undo, redo, cut, copy, paste, select all: they work in the web view only with this menu

	view := m.AddSubmenu("View")
	view.Add("Command Palette").SetAccelerator("cmdorctrl+k").OnClick(func(*application.Context) { s.press("k", false) })
	view.Add("Show or Hide the Explorer").SetAccelerator("cmdorctrl+b").OnClick(func(*application.Context) { s.press("b", false) })
	view.AddSeparator()
	view.AddRole(application.ZoomIn)
	view.AddRole(application.ZoomOut)
	view.AddRole(application.ResetZoom)
	view.AddSeparator()
	view.AddRole(application.ToggleFullscreen)

	m.AddRole(application.WindowMenu)

	help := m.AddSubmenu("Help")
	help.Add("Open the Log Folder").OnClick(func(*application.Context) { s.open(filepath.Join(s.home, "logs")) })
	help.Add("Show the Data Folder").OnClick(func(*application.Context) { s.open(s.home) })
	help.Add("Command Palette (every command)").OnClick(func(*application.Context) { s.press("k", false) })

	s.wails.Menu.SetApplicationMenu(m)
}

func (s *shell) open(path string) {
	if err := s.wails.Browser.OpenFile(path); err != nil {
		s.log.Warn("could not open a folder", "path", path, "err", err)
	}
}
