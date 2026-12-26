package library_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ulleo/ucm/internal/library"
	"github.com/ulleo/ucm/internal/local"
)

func TestLocalRootsProtectedWhenOpeningWithoutProfile(t *testing.T) {
	p := library.Paths{Database: filepath.Join(t.TempDir(), "work.db")}
	s := scanLibrary(t, p)
	for _, src := range []local.Source{
		{Name: "空目录", Root: t.TempDir()},
		{Name: "已停用", Root: t.TempDir(), Disabled: true},
	} {
		if _, err := s.SaveLocalSource(src); err != nil {
			t.Fatal(err)
		}
		for _, target := range []string{src.Root, filepath.Join(src.Root, "output"), filepath.Dir(src.Root)} {
			p.Kavita = target
			if _, err := desktop(t, t.TempDir()).Configure(library.Setup{Mode: "open", Paths: p}); err == nil {
				t.Errorf("未读取原配置时允许书库与%s重叠：%s", src.Name, target)
			}
		}
		p.Kavita = ""
		profile := filepath.Join(src.Root, "desktop.yaml")
		if _, err := library.NewDesktop(nil, profile).Configure(library.Setup{Mode: "open", Paths: p}); err == nil {
			t.Errorf("允许将设置保存到%s", src.Name)
		}
		if entries, err := os.ReadDir(src.Root); err != nil || len(entries) != 0 {
			t.Fatalf("打开工作库写入了%s：%v %v", src.Name, entries, err)
		}
	}
}

func TestLocalImportProtectsRootsBeforeBackup(t *testing.T) {
	p := library.Paths{Database: filepath.Join(t.TempDir(), "original.db")}
	s := scanLibrary(t, p)
	root := t.TempDir()
	if _, err := s.SaveLocalSource(local.Source{Name: "已停用", Root: root, Disabled: true}); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(t.TempDir(), "source")
	galleryLink(t, root, alias)
	for _, paths := range []library.Paths{
		{Database: filepath.Join(alias, "restored.db")},
		{Database: filepath.Join(t.TempDir(), "work.db"), Kavita: filepath.Join(alias, "output")},
	} {
		req := library.Setup{Mode: "import", LegacyDatabase: p.Database, Paths: paths}
		if _, err := desktop(t, t.TempDir()).Configure(req); err == nil {
			t.Error("导入旧库时未拒绝与来源重叠的路径")
		}
		for _, file := range []string{paths.Database, paths.Database + ".backup"} {
			if _, err := os.Stat(file); !os.IsNotExist(err) {
				t.Errorf("确认来源隔离前创建了文件：%s", file)
			}
		}
	}
}

func TestLocalRetainsRemountedRootAcrossRestart(t *testing.T) {
	for _, action := range []string{"移除来源", "直接打包"} {
		t.Run(action, func(t *testing.T) {
			root, first, second := t.TempDir(), t.TempDir(), t.TempDir()
			p := library.Paths{Database: filepath.Join(root, "work.db"), Kavita: t.TempDir()}
			s := scanLibrary(t, p)
			alias := filepath.Join(root, "source")
			galleryLink(t, first, alias)
			src, err := s.SaveLocalSource(local.Source{Name: "移动盘", Root: alias})
			if err != nil {
				t.Fatal(err)
			}
			var gid string
			if action == "直接打包" {
				localPage(t, first, "书", "图片")
				localPage(t, second, "书", "图片")
				gid = groupedLocalBook(t, s, src, "书")
			}
			if err := os.Rename(alias, filepath.Join(root, "old")); err != nil {
				t.Fatal(err)
			}
			galleryLink(t, second, alias)
			if action == "直接打包" {
				if _, err := s.Pack(gid); err != nil {
					t.Fatal(err)
				}
			} else {
				plan, err := s.PreviewLocalRemoval(src.ID)
				if err != nil {
					t.Fatal(err)
				}
				if err := s.RemoveLocalSource(src.ID, plan.Token); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Rename(alias, filepath.Join(root, "moved")); err != nil {
				t.Fatal(err)
			}
			s = desktop(t, root)
			if _, err := s.Resume(); err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{first, second, alias} {
				p.Kavita = name
				if _, err := s.Configure(library.Setup{Mode: "save", Paths: p}); err == nil {
					t.Errorf("允许覆盖来源的历史位置：%s", name)
				}
			}
		})
	}
}

func TestLocalScanRetainsPhysicalRootOfPreviouslyOfflineSource(t *testing.T) {
	root, volume := t.TempDir(), t.TempDir()
	p := library.Paths{Database: filepath.Join(root, "work.db")}
	s := scanLibrary(t, p)
	src, err := s.SaveLocalSource(local.Source{Name: "离线盘", Root: filepath.Join(root, "drive")})
	if err != nil {
		t.Fatal(err)
	}
	localPage(t, volume, "书", "图片")
	galleryLink(t, volume, src.Root)
	applyLocal(t, s, src, localPreview(t, s, src), library.LocalChoice{Path: "书", Action: "import"})
	if err := os.Rename(src.Root, filepath.Join(root, "moved")); err != nil {
		t.Fatal(err)
	}
	s = desktop(t, root)
	if _, err := s.Resume(); err != nil {
		t.Fatal(err)
	}
	p.Kavita = filepath.Join(volume, "未扫描")
	if _, err := s.Configure(library.Setup{Mode: "save", Paths: p}); err == nil {
		t.Fatal("磁盘再次离线后丢失了已确认来源的物理根目录")
	}
}

func TestLocalSourceRedirectStopsLogWritesImmediately(t *testing.T) {
	root := t.TempDir()
	s := desktop(t, root)
	library.EnableDiagnostics(s)
	if _, err := s.Configure(library.Setup{Mode: "create", Paths: library.Paths{Database: filepath.Join(root, "work.db")}}); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(root, "drive")
	if _, err := s.SaveLocalSource(local.Source{Name: "离线盘", Root: alias}); err != nil {
		t.Fatal(err)
	}
	logs := filepath.Join(root, "profile", "logs")
	path := filepath.Join(logs, "activity.jsonl")
	before := readBytes(t, path)
	galleryLink(t, logs, alias)
	d := library.Dialogs{Library: s}
	d.RecordAction("Tree", "ok", 1)
	if err := s.ServiceShutdown(); err != nil {
		t.Fatal(err)
	}
	if got := readBytes(t, path); string(got) != string(before) {
		t.Fatal("新增来源重新指向日志目录后仍有写入")
	}
}

func TestLocalHistoryStopsArchiveWriteAndRemovalAfterRedirect(t *testing.T) {
	s, p, path, bin := packedRemoval(t)
	old := readBytes(t, path)
	alias := filepath.Join(t.TempDir(), "offline")
	history := library.Paths{Database: filepath.Join(t.TempDir(), "history.db")}
	other := scanLibrary(t, history)
	if _, err := other.SaveLocalSource(local.Source{Name: "离线盘", Root: alias, Disabled: true}); err != nil {
		t.Fatal(err)
	}
	for _, paths := range []library.Paths{history, p} {
		if _, err := s.Configure(library.Setup{Mode: "open", Paths: paths}); err != nil {
			t.Fatal(err)
		}
	}
	plan, err := s.PrepareRemoval("ehv:42")
	if err != nil {
		t.Fatal(err)
	}
	galleryLink(t, filepath.Dir(path), alias)
	if result, err := s.RemoveArchive(plan.GID, plan.Confirmation); err == nil || result.Removed || !strings.Contains(err.Error(), "本地来源") {
		t.Fatalf("移除前应提示本地来源与目标书库重叠：%+v %v", result, err)
	}
	if _, err := s.Pack(plan.GID); err == nil {
		t.Fatal("重写了历史来源中的书")
	}
	if _, err := os.Stat(bin); !os.IsNotExist(err) || string(readBytes(t, path)) != string(old) {
		t.Fatal("已登记的 CBZ 被改动")
	}
}

func TestLocalSourceRejectedBeforeSavingProfile(t *testing.T) {
	s, src := newLocalSource(t)
	localPage(t, src.Root, "书", "图片")
	applyLocal(t, s, src, localPreview(t, s, src), library.LocalChoice{Path: "书", Action: "import"})
	dir := filepath.Join(filepath.Dir(s.Settings().Database), "profile")
	profile := filepath.Join(dir, "desktop.yaml")
	before := readBytes(t, profile)
	if _, err := s.SaveLocalSource(local.Source{Name: "冲突", Root: dir}); err == nil {
		t.Fatal("允许将设置所在目录作为本地来源")
	}
	if got := readBytes(t, profile); string(got) != string(before) {
		t.Fatal("拒绝来源前写入了该目录中的配置")
	}
}
