package main

import (
	_ "embed"
	"runtime"
	"sync/atomic"

	"github.com/ulleo/ucm/internal/library"
	"github.com/ulleo/ucm/internal/loginitem"
	"github.com/ulleo/ucm/internal/remote"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

//go:embed frontend/dist/tray.png
var trayIcon []byte

//go:embed frontend/dist/tray-dark.png
var trayIconDark []byte

// A login launch must not bring an already-running user session to the front.
func loginLaunch(args []string) bool {
	return len(args) == 2 && args[1] == loginitem.BackgroundArg
}

type desktopTray struct {
	app       *application.App
	window    *application.WebviewWindow
	viewer    *remote.Service
	quitting  atomic.Bool
	icon      *application.SystemTray
	colorIcon bool
	menu      *application.Menu
	reader    *Reader
}

// After startup, only the UI thread changes the active window. Let Wails
// destroy the native window and its WebView on every close.
func (t *desktopTray) createWindow() {
	w := t.app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title: "ucm", URL: "/",
		Width: 1120, Height: 760,
		MinWidth: 820, MinHeight: 520,
	})
	t.window = w
	w.RegisterHook(events.Common.WindowClosing, func(*application.WindowEvent) {
		application.InvokeSync(func() {
			if t.window != w || t.quitting.Load() {
				return
			}
			t.window = nil
			t.reader.reset()
			if remote.Background(t.viewer) {
				setDockVisible(false)
				return
			}
			t.quit()
		})
	})
}

func (t *desktopTray) quit() {
	if !t.quitting.Swap(true) {
		t.app.Quit()
	}
}

func (t *desktopTray) open() {
	application.InvokeSync(func() {
		if t.quitting.Load() {
			return
		}
		setDockVisible(true)
		if t.window == nil {
			library.ReopeningWindow(t.reader.books)
			t.createWindow()
		}
		t.app.Show()
		if t.window.IsMinimised() {
			t.window.UnMinimise()
		}
		t.window.Show().Focus()
	})
}

// Update native items on the UI thread. A menu action always requests
// the displayed operation, even if a setting changed while it was open.
func (t *desktopTray) update() {
	if t.quitting.Load() {
		return
	}
	background, enabled, colorIcon := remote.TrayState(t.viewer)
	// Wails keeps the macOS template flag on SetIcon. Replace the status
	// item when switching styles so the original colors are restored.
	if t.icon != nil && (!background || t.colorIcon != colorIcon) {
		t.icon.Destroy()
		t.menu.Destroy()
		t.icon, t.menu = nil, nil
	}
	if !background {
		if t.window == nil {
			t.open()
		}
		return
	}
	if t.icon == nil {
		t.icon = t.app.SystemTray.New().OnClick(t.open)
		t.colorIcon = colorIcon
		t.icon.SetTooltip("ucm")
		if colorIcon {
			t.icon.SetIcon(appIcon)
			if runtime.GOOS == "windows" {
				t.icon.SetDarkModeIcon(appIcon)
			}
		} else if runtime.GOOS == "darwin" {
			t.icon.SetTemplateIcon(trayIcon)
		} else {
			t.icon.SetIcon(trayIcon).SetDarkModeIcon(trayIconDark)
		}
		t.menu = application.NewMenu()
	} else {
		t.menu.Clear()
	}
	t.menu.Add("打开 ucm").OnClick(func(*application.Context) { t.open() })
	label := "启动远程阅读"
	if enabled {
		label = "停止远程阅读"
	}
	t.menu.Add(label).OnClick(func(*application.Context) {
		if _, err := t.viewer.SetEnabled(!enabled); err != nil {
			t.open()
			t.app.Dialog.Error().SetTitle("远程阅读").SetMessage(err.Error()).Show()
		}
	})
	t.menu.AddSeparator()
	t.menu.Add("完全退出 ucm").OnClick(func(*application.Context) { t.quit() })
	t.icon.SetMenu(t.menu)
}
