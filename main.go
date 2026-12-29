package main

import (
	"embed"
	"log"
	"os"
	"path/filepath"

	"github.com/ulleo/ucm/internal/library"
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
	// Keep the existing profile and single-instance key across the rename.
	profile := filepath.Join(configDir, "EHV Organizer")
	books := library.NewDesktop(chooseLibrary, filepath.Join(profile, "desktop.yaml"))
	library.EnableDiagnostics(books)
	reader := &Reader{books: books}
	library.OnLibrarySwitch(books, reader.reset)
	files := &library.Dialogs{Library: books, Pick: choosePath, OpenFolder: func(path string) error {
		return application.Get().Env.OpenFileManager(path, false)
	}, OpenURL: func(address string) error {
		return application.Get().Browser.OpenURL(address)
	}}
	app := application.New(application.Options{
		Name:           "ucm",
		Icon:           appIcon,
		SingleInstance: &application.SingleInstanceOptions{UniqueID: "com.github.ulleo.ehv-organizer"},
		Services: []application.Service{
			application.NewService(books),
			application.NewService(files),
			application.NewService(reader),
		},
		Assets: application.AssetOptions{
			Handler:    application.BundledAssetFileServer(assets),
			Middleware: reader.images,
		},
		Mac: application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: true},
	})
	// Only the primary instance may restore listeners. Stop them before
	// the library service waits for any outstanding writes on shutdown.
	viewer := remote.Desktop(remote.Options{
		Books: books, StateDir: filepath.Join(profile, "viewer"), Version: files.AppVersion(),
		APK: viewerAPK, Manifest: viewerManifest,
		PickAPK: func() (string, error) {
			return app.Dialog.SaveFile().SetMessage("导出 ucm Viewer 安装包").
				SetFilename("ucm-viewer.apk").AddFilter("Android 安装包", "*.apk").
				CanCreateDirectories(false).PromptForSingleSelection()
		},
	})
	app.RegisterService(application.NewService(viewer))
	app.OnShutdown(func() { viewer.ServiceShutdown() })
	library.OnTaskProgress(books, func(p tasks.Progress) {
		app.Event.Emit("ehv:task-progress", p)
	})
	mainWindow := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title: "ucm",
		Width: 1120, Height: 760,
		MinWidth: 820, MinHeight: 520,
		URL: "/",
	})
	mainWindow.RegisterHook(events.Common.WindowClosing, func(*application.WindowEvent) {
		viewer.ServiceShutdown()
		reader.reset()
	})
	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
