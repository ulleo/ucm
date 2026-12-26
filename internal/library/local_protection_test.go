package library_test

import (
	"os"
	"path/filepath"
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
