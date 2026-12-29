package main

import (
	"runtime"
	"sync/atomic"

	"github.com/ulleo/ucm/internal/loginitem"
	"github.com/ulleo/ucm/internal/remote"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// A login launch must not bring an already-running user session to the front.
func loginLaunch(args []string) bool {
	return len(args) == 2 && args[1] == loginitem.BackgroundArg
}

type desktopTray struct {
	app           *application.App
	window        *application.WebviewWindow
	viewer        *remote.Service
	quitting      atomic.Bool
	icon          *application.SystemTray
	menu          *application.Menu
	pendingWindow bool // only accessed on the UI thread
}

func (t *desktopTray) open() {
	application.InvokeSync(func() {
		if t.quitting.Load() {
			return
		}
		showInDock()
		if t.pendingWindow {
			t.pendingWindow = false
			t.window.SetURL("/")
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
	background, enabled := remote.TrayState(t.viewer)
	if !background {
		if t.icon != nil {
			t.icon.Destroy()
			t.icon, t.menu = nil, nil
			if !t.window.IsVisible() {
				t.open()
			}
		}
		return
	}
	if t.icon == nil {
		t.icon = t.app.SystemTray.New().SetIcon(appIcon)
		t.icon.SetTooltip("ucm")
		if runtime.GOOS == "windows" {
			t.icon.SetDarkModeIcon(appIcon)
			t.icon.OnClick(t.icon.OpenMenu)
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
	t.menu.Add("完全退出 ucm").OnClick(func(*application.Context) {
		t.quitting.Store(true)
		t.app.Quit()
	})
	t.icon.SetMenu(t.menu)
}
