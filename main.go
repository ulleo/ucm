package main

import (
	"embed"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sync"

	"github.com/ulleo/ucm/internal/library"
	"github.com/ulleo/ucm/internal/loginitem"
	"github.com/ulleo/ucm/internal/remote"
	"github.com/ulleo/ucm/internal/tasks"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

//go:embed all:frontend/dist
var assets embed.FS

//go:embed frontend/dist/ucm.png
var appIcon []byte

func chooseLibrary() (string, error) {
	return application.Get().Dialog.OpenFile().
		SetTitle("选择 ucm 整理库").
		CanChooseFiles(true).
		CanCreateDirectories(false).
		PromptForSingleSelection()
}

func choosePath(kind string) (string, error) {
	dialog := application.Get().Dialog
	dir := kind == "directory"
	return dialog.OpenFile().CanChooseDirectories(dir).CanChooseFiles(!dir).CanCreateDirectories(false).PromptForSingleSelection()
}

func main() {
	configDir, err := os.UserConfigDir()
	if err != nil {
		log.Fatal(err)
	}
	profile := filepath.Join(configDir, "ucm")
	settings := filepath.Join(profile, "desktop.yaml")
	books := library.NewDesktop(chooseLibrary, settings)
	library.EnableDiagnostics(books)
	shelf := &DesktopShelf{books: books, profile: settings}
	reader := &Reader{books: books, shelf: shelf}
	shelf.stale = reader.closeStaleShelf
	library.OnLibrarySwitch(books, reader.resetLocal)
	library.OnTargetSwitch(books, reader.resetTarget)
	files := &library.Dialogs{Library: books, Pick: choosePath, OpenFolder: func(path string) error {
		return application.Get().Env.OpenFileManager(path, false)
	}, OpenURL: func(address string) error {
		return application.Get().Browser.OpenURL(address)
	}}
	login := loginLaunch(os.Args)
	tray := &desktopTray{reader: reader}
	mac := application.MacOptions{}
	if login {
		mac.ActivationPolicy = application.ActivationPolicyAccessory
	}
	ready := make(chan struct{})
	app := application.New(application.Options{
		Name: "ucm",
		Icon: appIcon,
		SingleInstance: &application.SingleInstanceOptions{UniqueID: "com.github.ulleo.ehv-organizer",
			OnSecondInstanceLaunch: func(data application.SecondInstanceData) {
				if !loginLaunch(data.Args) {
					<-ready
					tray.open()
				}
			}},
		Services: []application.Service{
			application.NewService(books),
			application.NewService(files),
			application.NewService(reader),
		},
		Assets: application.AssetOptions{
			Handler:    application.BundledAssetFileServer(assets),
			Middleware: func(next http.Handler) http.Handler { return shelf.covers(reader.images(next)) },
		},
		Mac: mac,
		// The main window's close hook decides whether to keep the tray
		// running. A reader window can be the last native window to close.
		Windows: application.WindowsOptions{DisableQuitOnLastWindowClosed: true},
	})
	// Keep the old single-instance key. Only its owner can migrate the
	// previous profile, before Viewer reads the device and library identities.
	shelf.recovery = library.PrepareDesktop(books) != nil
	// Only the primary instance may restore listeners. Stop them before
	// the library service waits for any outstanding writes on shutdown.
	viewer := remote.Desktop(remote.Options{
		Books: books, StateDir: filepath.Join(profile, "viewer"), Version: files.AppVersion(),
		LoginLaunch: login, SetLoginItem: loginitem.SetEnabled,
		ControlsChanged: func() { application.InvokeAsync(tray.update) },
		APK:             viewerAPK, Manifest: viewerManifest,
		PickAPK: func(filename string) (string, error) {
			return app.Dialog.SaveFile().SetMessage("导出 ucm Viewer 安装包").
				SetFilename(filename).AddFilter("Android 安装包", "*.apk").
				CanCreateDirectories(false).PromptForSingleSelection()
		},
	})
	if login && !remote.Background(viewer) {
		return
	}
	app.RegisterService(application.NewService(viewer))
	shelf.revoked = func(key string) { app.Event.Emit("ucm:shelf-revoked", key) }
	shelf.client = remote.NewDesktopClient(books, shelf.loginExpired)
	app.RegisterService(application.NewService(shelf))
	app.OnShutdown(func() {
		tray.quitting.Store(true)
		viewer.ServiceShutdown()
	})
	library.OnTaskProgress(books, func(p tasks.Progress) {
		app.Event.Emit("ehv:task-progress", p)
	})
	tray.app, tray.viewer = app, viewer
	if !login {
		tray.createWindow()
	}
	tray.update()
	// A login launch has no WebView to send WindowRuntimeReady.
	signalReady := sync.OnceFunc(func() { close(ready) })
	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		signalReady()
	})
	app.Event.RegisterApplicationEventHook(events.Mac.ApplicationShouldHandleReopen, func(event *application.ApplicationEvent) {
		if !event.Context().HasVisibleWindows() {
			event.Cancel()
			tray.open()
		}
	})
	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
