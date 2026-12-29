package library_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ulleo/ucm/internal/library"
	"github.com/ulleo/ucm/internal/local"
	"github.com/ulleo/ucm/internal/tasks"
)

func previewTask(t *testing.T, s *library.Service, src local.Source) tasks.Progress {
	t.Helper()
	return runScan(t, s, "local_preview", func() (string, error) { return s.StartLocalPreview(src.ID) })
}

func TestLocalTasksKeepCandidatesOutOfEventsAndApplyOnlyTheSelection(t *testing.T) {
	s, src := newLocalSource(t)
	localPage(t, src.Root, "春", "春")
	localPage(t, src.Root, "夏", "夏")
	localPage(t, src.Root, "秋", "秋")
	for _, name := range []string{"不可读.zip", "春/ComicInfo.xml"} {
		if err := os.WriteFile(filepath.Join(src.Root, name), []byte("invalid"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	terminal := make(chan tasks.Progress, 1)
	library.OnTaskProgress(s, func(p tasks.Progress) {
		if p.Phase == "local_preview" && p.Status != "running" {
			terminal <- p
		}
	})
	p := previewTask(t, s, src)
	if p.Status != "completed" || p.Result == nil || p.Result.Total != 3 || p.Result.New != 3 ||
		p.Result.SourceID != src.ID || p.Result.SourceName != src.Name || p.Result.PreviewWarnings != 2 {
		t.Fatal(p, p.Result)
	}
	if !s.TaskSeen(p.ID) {
		t.Fatal("无法确认已读")
	}
	preview, err := s.LocalPreviewResult(p.ID)
	if err != nil || preview.Source.ID != src.ID || preview.Source.Root != src.Root || len(preview.Items) != 3 ||
		len(preview.Warnings) != 1 || preview.Token == "" || preview.Token != localPreview(t, s, src).Token {
		t.Fatal(preview, err)
	}
	select {
	case event := <-terminal:
		if !reflect.DeepEqual(p, event) {
			t.Fatal("快照与终态事件不同", p, event)
		}
		raw, err := json.Marshal(event)
		if err != nil || strings.Contains(string(raw), preview.Token) || strings.Contains(string(raw), "春") ||
			strings.Contains(string(raw), "不可读.zip") || strings.Contains(string(raw), src.Root) {
			t.Fatal("任务携带了预览明细", string(raw), err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("未收到预览完成事件")
	}
	if page, err := s.List(1); err != nil || page.Total != 0 {
		t.Fatal("预览不应导入作品", page, err)
	}
	choices := []library.LocalChoice{
		{Path: "春", Action: "import", Metadata: &local.Metadata{Title: "修订", Tags: []local.Tag{{Namespace: "artist", Name: "画师"}}},
			Batch: []library.BatchTagEdit{
				{Language: "zh", Tags: []library.TagKey{{Namespace: "artist", Name: "合著者"}}},
				{Language: "ja", Tags: []library.TagKey{{Namespace: "group", Name: "社团"}}},
			}},
		{Path: "秋", Action: "ignore"},
	}
	applied := runScan(t, s, "local_apply", func() (string, error) {
		id, err := s.StartLocalApply(src.ID, preview.Token, choices)
		choices[0].Metadata.Title, choices[0].Metadata.Tags[0].Name, choices[1].Action = "迟到", "迟到", "import"
		choices[0].Batch[0].Language, choices[0].Batch[1].Tags[0].Name = "迟到", "迟到"
		return id, err
	})
	if applied.Status != "completed" || applied.Result == nil || applied.Result.SourceID != src.ID ||
		applied.Result.SourceName != src.Name || applied.Result.Total != 2 || applied.Result.New != 1 ||
		applied.Current != 2 || applied.Total != 2 || applied.Result.PreviewWarnings != 0 {
		t.Fatal(applied, applied.Result)
	}
	if _, err := s.LocalPreviewResult(p.ID); err == nil {
		t.Fatal("已提交的预览仍可取回")
	}
	root := filepath.Dir(s.Settings().Database)
	if err := s.ServiceShutdown(); err != nil {
		t.Fatal(err)
	}
	next := desktop(t, root)
	page, err := next.Resume()
	if err != nil || page.Total != 1 || page.Items[0].Title != "修订" {
		t.Fatal(page, err)
	}
	if d, err := next.Detail(page.Items[0].GID); err != nil || d.Language != "zh" || len(d.Tags) != 3 ||
		d.Tags[0].Name != "画师" || d.Tags[1].Name != "合著者" || d.Tags[2].Name != "社团" {
		t.Fatal(d, err)
	}
	if got, err := next.TaskProgress(""); err != nil || !reflect.DeepEqual(got, applied) {
		t.Fatal("未恢复未读的确认结果", got, err)
	}
	if p := previewTask(t, next, src); p.Result == nil || p.Result.Total != 2 || p.Result.New != 1 {
		t.Fatal("复扫应跳过已忽略项并区分已导入项", p, p.Result)
	}
}

func TestLocalApplyTaskRechecksOriginalsAndRollsBackAllChoices(t *testing.T) {
	s, src := newLocalSource(t)
	localPage(t, src.Root, "一", "1")
	localPage(t, src.Root, "二", "2")
	p := previewTask(t, s, src)
	preview, err := s.LocalPreviewResult(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	choices := []library.LocalChoice{{Path: "一", Action: "import"}, {Path: "二", Action: "import", Metadata: &local.Metadata{Title: " "}}}
	run := func(want string) {
		t.Helper()
		got := runScan(t, s, "local_apply", func() (string, error) {
			return s.StartLocalApply(src.ID, preview.Token, choices)
		})
		if got.Status != "failed" || got.Result != nil || !strings.Contains(got.Message, want) {
			t.Fatal(got)
		}
		if page, err := s.List(1); err != nil || page.Total != 0 {
			t.Fatal("未整批回滚", page, err)
		}
	}
	run("原标题")
	if got, err := s.LocalPreviewResult(p.ID); err != nil || got.Token != preview.Token {
		t.Fatal("填写错误不应消耗预览", got, err)
	}
	choices[1].Metadata = nil
	localPage(t, src.Root, "一", "改动")
	run("重新预览")
}

func TestLocalPreviewTaskIsBoundToTheCurrentLibraryAndSession(t *testing.T) {
	s, src := newLocalSource(t)
	localPage(t, src.Root, "一", "1")
	previous, current := previewTask(t, s, src), previewTask(t, s, src)
	for _, id := range []string{"", "无关任务", previous.ID} {
		if _, err := s.LocalPreviewResult(id); err == nil {
			t.Fatal("返回了其他任务的预览", id)
		}
	}
	if _, err := s.LocalPreviewResult(current.ID); err != nil {
		t.Fatal(err)
	}
	original := s.Settings()
	other := library.Paths{Database: filepath.Join(t.TempDir(), "other.db")}
	for _, setup := range []library.Setup{{Mode: "create", Paths: other}, {Mode: "open", Paths: original}} {
		if _, err := s.Configure(setup); err != nil {
			t.Fatal(err)
		}
		if _, err := s.LocalPreviewResult(current.ID); err == nil {
			t.Fatal("切换工作库后仍能读取旧预览")
		}
	}
	latest := previewTask(t, s, src)
	if latest.Status != "completed" || latest.Seen {
		t.Fatal(latest)
	}
	if err := s.ServiceShutdown(); err != nil {
		t.Fatal(err)
	}
	next := desktop(t, filepath.Dir(original.Database))
	if _, err := next.Resume(); err != nil {
		t.Fatal(err)
	}
	if p, err := next.TaskProgress(""); err != nil || p.ID != "" {
		t.Fatal("重启后恢复了已失效的预览", p, err)
	}
	for _, service := range []*library.Service{s, next} {
		if _, err := service.LocalPreviewResult(latest.ID); err == nil {
			t.Fatal("退出后仍可获取未确认预览")
		}
	}
	readOnly := library.New(func() (string, error) { return original.Database, nil })
	if _, err := readOnly.Open(); err != nil {
		t.Fatal(err)
	}
	if id, err := readOnly.StartLocalPreview(src.ID); err == nil || id != "" {
		t.Fatal("只读库允许后台预览", id, err)
	}
	if id, err := readOnly.StartLocalApply(src.ID, "过期", nil); err == nil || id != "" {
		t.Fatal("只读库允许后台确认", id, err)
	}
}

func TestLocalPreviewOutlivesTaskHistoryUntilSourceChanges(t *testing.T) {
	s, src := newLocalSource(t)
	localPage(t, src.Root, "一", "1")
	ready := previewTask(t, s, src)
	if !s.TaskSeen(ready.ID) {
		t.Fatal(ready)
	}
	for range 17 {
		if p := scan(t, s); p.Status != "completed" {
			t.Fatal(p)
		}
	}
	if _, err := s.TaskProgress(ready.ID); err == nil {
		t.Fatal("预览应已移出任务历史")
	}
	failed := previewTask(t, s, local.Source{ID: "已移除"})
	if _, err := s.LocalPreviewResult(failed.ID); failed.Status != "failed" || err == nil {
		t.Fatal("失败任务返回了之前的预览", failed, err)
	}
	if got, err := s.LocalPreviewResult(ready.ID); err != nil || got.Source.ID != src.ID {
		t.Fatal("后续任务误清空了预览", got, err)
	}
	if ref := s.PendingLocalPreview(); ref == nil || ref.Task != ready.ID || ref.Source != src.ID {
		t.Fatal("重新加载窗口后找不到预览", ref)
	}
	src.Name = "新名称"
	if _, err := s.SaveLocalSource(src); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LocalPreviewResult(ready.ID); err == nil || s.PendingLocalPreview() != nil {
		t.Fatal("来源已修改，仍能读取之前的预览")
	}
	again := previewTask(t, s, src)
	plan, err := s.PreviewLocalRemoval(src.ID)
	if err != nil || again.Status != "completed" {
		t.Fatal(again, err)
	}
	if err := s.RemoveLocalSource(src.ID, plan.Token); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LocalPreviewResult(again.ID); err == nil {
		t.Fatal("来源已移除，仍能读取之前的预览")
	}
}

func TestLocalPreviewRechecksMissingPackedArchive(t *testing.T) {
	s, src := newLocalSource(t)
	writeLegacy(t, filepath.Join(src.Root, "四季.zip"), oldEntry{"1.jpg", "春", 0})
	gid := groupedLocalBook(t, s, src, "四季.zip")
	packed, err := s.Pack(gid)
	if err != nil {
		t.Fatal(err)
	}
	if p := previewTask(t, s, src); p.Result == nil || p.Result.StalePacked != 0 || p.Result.Unverified != 0 {
		t.Fatal(p, p.Result)
	}
	if err := os.Remove(filepath.Join(s.Settings().Kavita, packed.Path)); err != nil {
		t.Fatal(err)
	}
	localPage(t, src.Root, "新书", "新")
	before := localPreview(t, s, src)
	if d, err := s.Detail(gid); err != nil || d.Status != "packed" {
		t.Fatal("同步预览只能读取工作库", d, err)
	}
	p := previewTask(t, s, src)
	if p.Status != "completed" || p.Result == nil || p.Result.StalePacked != 1 ||
		p.Result.Missing != 1 || p.Result.Unverified != 0 || p.Result.New != 1 {
		t.Fatal(p, p.Result)
	}
	d, err := s.Detail(gid)
	if err != nil {
		t.Fatal(err)
	}
	if d.Status != "organized" || d.PackedPath != packed.Path || d.TargetFolder != "精选" {
		t.Fatalf("删除 CBZ 后复扫本地源，状态 = %s，期望 organized 且保留登记路径", d.Status)
	}
	if page, err := s.List(1); err != nil || page.Total != 1 {
		t.Fatal("尚未确认新书", page, err)
	}
	preview, err := s.LocalPreviewResult(p.ID)
	if err != nil || preview.Token == before.Token || preview.Token != localPreview(t, s, src).Token {
		t.Fatal("应按回退后的工作库生成预览", err)
	}
	applyLocal(t, s, src, preview, library.LocalChoice{Path: "新书", Action: "import"})
	if p := previewTask(t, s, src); p.Result == nil || p.Result.StalePacked != 0 {
		t.Fatal("重复扫描不应重复回退", p, p.Result)
	}
	if next, err := s.Pack(gid); err != nil || next.Path != packed.Path {
		t.Fatal("重打应沿用原路径", next, err)
	}
}

func TestLocalPreviewDistinguishesEmptyArchiveRootFromUnverified(t *testing.T) {
	s, src := newLocalSource(t)
	localPage(t, src.Root, "四季", "春")
	gid := groupedLocalBook(t, s, src, "四季")
	packed, err := s.Pack(gid)
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.SaveLocalSource(local.Source{Name: "其他", Root: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	root := s.Settings().Kavita
	if err := os.Rename(root, filepath.Join(t.TempDir(), "离线")); err != nil {
		t.Fatal(err)
	}
	check := func(source local.Source, unverified, stale int, status string) {
		t.Helper()
		p := previewTask(t, s, source)
		if p.Result == nil || p.Result.Unverified != unverified || p.Result.StalePacked != stale {
			t.Fatal(p, p.Result)
		}
		if d, err := s.Detail(gid); err != nil || d.Status != status || d.PackedPath != packed.Path {
			t.Fatal(d, err)
		}
	}
	check(src, 1, 0, "packed")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	check(other, 0, 0, "packed")
	group := filepath.Dir(filepath.Join(root, packed.Path))
	if err := os.Symlink(t.TempDir(), group); err == nil {
		check(src, 1, 0, "packed")
		if err := os.Remove(group); err != nil {
			t.Fatal(err)
		}
	}
	check(src, 0, 1, "organized")
}

func TestLocalPreviewCommitFailureKeepsPackedStatusAndPreviousPreview(t *testing.T) {
	s, src := newLocalSource(t)
	localPage(t, src.Root, "春", "春")
	gid := groupedLocalBook(t, s, src, "春")
	packed, err := s.Pack(gid)
	if err != nil {
		t.Fatal(err)
	}
	previous := previewTask(t, s, src)
	if err := os.Remove(filepath.Join(s.Settings().Kavita, packed.Path)); err != nil {
		t.Fatal(err)
	}
	editPack(t, s, `CREATE TABLE fail(gid TEXT REFERENCES manga(gid) DEFERRABLE INITIALLY DEFERRED);
		CREATE TRIGGER reject AFTER UPDATE OF status ON manga BEGIN INSERT INTO fail VALUES('missing'); END;`)
	if p := previewTask(t, s, src); p.Status != "failed" || p.Result != nil {
		t.Fatal("提交失败不能报告成功回退", p)
	}
	if d, err := s.Detail(gid); err != nil || d.Status != "packed" || d.PackedPath != packed.Path {
		t.Fatal("提交失败未回滚", d, err)
	}
	if ref := s.PendingLocalPreview(); ref == nil || ref.Task != previous.ID {
		t.Fatal("提交失败替换了上次成功的预览", ref)
	}
}
