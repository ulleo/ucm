package library

import (
	"cmp"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/ulleo/ucm/internal/cbz"
	"github.com/ulleo/ucm/internal/tasks"
)

type scanMode string

const (
	quickScan scanMode = "scanning"
	deepScan  scanMode = "deep_scanning"
)

func (s *Service) StartScan() (string, error) {
	return s.startScan(quickScan, false)
}

func (s *Service) StartDeepScan() (string, error) {
	return s.startScan(deepScan, false)
}

func (s *Service) StartDeepScanWithWebP() (string, error) {
	return s.startScan(deepScan, true)
}

func (s *Service) startScan(mode scanMode, checkSources bool) (string, error) {
	return s.startTask(string(mode), func(db *sql.DB, p Paths, report tasks.Report) (tasks.Result, error) {
		return s.scan(db, p, report, mode, checkSources)
	})
}

var galleryPrefix = regexp.MustCompile(`^(\p{Nd}+)(?:-|$)`)

type scanFolder struct{ gid, title, path string }

func (s *Service) scanFolders(p Paths, result *tasks.Result) ([]scanFolder, error) {
	entries, err := os.ReadDir(p.Download)
	if err != nil {
		return nil, errors.New("下载目录不存在或无法读取，请在「漫画来源」中检查 EhViewer 下载目录。")
	}
	var folders []scanFolder
	var aliases []string
	for _, entry := range entries {
		path := filepath.Join(p.Download, entry.Name())
		info, err := os.Stat(path)
		if err != nil {
			err = fmt.Errorf("无法检查下载目录：%w", err)
			if match := galleryPrefix.FindStringSubmatch(entry.Name()); match != nil && entry.IsDir() {
				err = bookScanFailure("ehv:"+match[1], issueScan, err)
			}
			return nil, err
		}
		if !info.IsDir() {
			continue
		}
		if !entry.IsDir() {
			aliases = append(aliases, path)
		}
		match := galleryPrefix.FindStringSubmatch(entry.Name())
		if match == nil {
			result.Warnings = append(result.Warnings, "无法识别作品目录："+entry.Name())
			continue
		}
		gid := "ehv:" + match[1]
		folders = append(folders, scanFolder{gid, cmp.Or(strings.TrimPrefix(entry.Name(), match[0]), match[1]), path})
	}
	if err := s.retainScanSources(p, aliases); err != nil {
		return nil, err
	}
	return folders, nil
}

// os.ReadDir sorts by name, so "<gid>" and all "<gid>-" candidates
// are adjacent. Exclude the entire group before importing even its first row.
func skipConflicts(folders []scanFolder, result *tasks.Result) ([]scanFolder, map[string]string) {
	unique := folders[:0]
	conflicts := make(map[string]string)
	var warnings []string
	for len(folders) > 0 {
		gid := folders[0].gid
		n := 1
		for n < len(folders) && folders[n].gid == gid {
			n++
		}
		if n == 1 {
			unique = append(unique, folders[0])
		} else {
			paths := make([]string, n)
			for i, f := range folders[:n] {
				paths[i] = f.path
			}
			conflicts[gid] = "对应多个下载目录，已跳过。请核对后重新扫描。\n" + strings.Join(paths, "\n")
			warnings = append(warnings, gid+" "+conflicts[gid])
		}
		folders = folders[n:]
	}
	result.SourceConflicts = len(conflicts)
	result.Warnings = append(warnings, result.Warnings...)
	return unique, conflicts
}

func (s *Service) scan(db *sql.DB, p Paths, report tasks.Report, mode scanMode, checkSources bool) (tasks.Result, error) {
	var result tasks.Result
	if mode == deepScan && p.Download == "" && p.Kavita == "" {
		return result, errors.New("请先设置目标书库或 EhViewer 下载目录。")
	}
	report(0, 0, "正在读取下载源和导出库")
	download := readableScanRoot(p.Download)
	syncDownloads := download != nil
	var folders []scanFolder
	var data map[string]*gallery
	var err error
	if syncDownloads {
		folders, err = s.scanFolders(p, &result)
		if err != nil {
			return result, err
		}
		data, err = loadExport(p.Export)
		if err != nil {
			return result, err
		}
	} else if mode != deepScan || p.Kavita == "" {
		return result, errors.New("下载目录不存在或无法读取，请在「漫画来源」中检查 EhViewer 下载目录。")
	} else if p.Download != "" {
		result.Warnings = append(result.Warnings, "EhViewer 下载目录不可用，已跳过下载同步和缺源清理。")
	}
	folders, conflicts := skipConflicts(folders, &result)
	if syncDownloads && data == nil {
		result.Warnings = append(result.Warnings, "EhViewer 导出库未配置或不存在。新增漫画按文件夹名建档，已有漫画保留原资料。")
	}
	root := readableScanRoot(p.Kavita)
	missing := make(map[string]bool)
	tx, err := db.Begin()
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	for gid, reason := range conflicts {
		if err := setBookIssue(tx, gid, issueScan, reason); err != nil {
			return result, err
		}
	}
	var unlinked map[string]string
	var scanIssues map[string]bool
	if len(folders) > 0 {
		scanIssues, err = issueGIDs(tx, issueScan)
		if err != nil {
			return result, err
		}
		unlinked, err = unlinkedBooks(tx)
		if err != nil {
			return result, err
		}
	}
	var library *cbz.Library
	if root != nil && len(unlinked) > 0 {
		library, err = cbz.NewLibrary(tx, p.Kavita, p.Download, p.Export)
		if err != nil {
			return result, err
		}
	}
	for i, folder := range folders {
		report(i+1, len(folders), "正在扫描 "+filepath.Base(folder.path))
		if path, ok := unlinked[folder.gid]; ok {
			if err := reconnectSource(tx, library, folder, path, &result); err != nil {
				return result, bookScanFailure(folder.gid, issueScan, err)
			}
			continue
		}
		g := data[folder.gid]
		added, err := importGallery(tx, folder.gid, folder.path, folder.title, g)
		if err != nil {
			return result, bookScanFailure(folder.gid, issueScan, err)
		}
		if scanIssues[folder.gid] {
			if err := setBookIssue(tx, folder.gid, issueScan, ""); err != nil {
				return result, err
			}
		}
		if data != nil && g == nil {
			missing[folder.gid] = added
		}
		if added {
			result.New++
		} else {
			result.Updated++
		}
		result.Total++
	}
	scope := scanScope{mode: mode, syncDownloads: syncDownloads, conflicts: conflicts}
	if len(data) != 0 {
		// The live writer holds an immediate transaction. A separate reader
		// sees the last committed metadata, and is only queried for archives
		// we couldn't open. Don't reconstruct every book twice on a quick scan.
		scope.beforeSync, err = s.openReader()
		if err != nil {
			return result, err
		}
		defer scope.beforeSync.Close()
	}
	if err := reconcile(tx, p, root, scope, report, &result); err != nil {
		return result, err
	}
	if len(missing) > 0 {
		warning, err := missingExportWarning(tx, missing)
		if err != nil {
			return result, err
		}
		if warning != "" {
			result.Warnings = append(result.Warnings, warning)
		}
	}
	var originals []sourceWebPBook
	if checkSources {
		originals, err = sourceWebPBooks(tx, folders)
		if err != nil {
			return result, err
		}
	}
	if syncDownloads && !os.SameFile(download, readableScanRoot(p.Download)) {
		return result, errors.New("扫描期间下载目录已变化或离线，已撤销本次扫描")
	}
	if err := tx.Commit(); err != nil {
		return result, fmt.Errorf("扫描结果提交失败，已回滚：%w", err)
	}
	// Never hold the write transaction for a long, read-only pixel check.
	if checkSources {
		if err := inspectSourceWebP(db, originals, report, &result); err != nil {
			return result, fmt.Errorf("原件 WebP 检查结果保存失败：%w", err)
		}
	}
	return result, nil
}

// Read the list titles and final statuses in one query, after CBZ reconciliation.
func missingExportWarning(tx *sql.Tx, addedByGID map[string]bool) (string, error) {
	ids, err := json.Marshal(addedByGID)
	if err != nil {
		return "", err
	}
	rows, err := tx.Query(`SELECT m.gid, coalesce(nullif(m.final_title,''),m.title), m.status
		FROM json_each(?) j JOIN manga m ON m.gid=j.key ORDER BY m.gid`, string(ids))
	if err != nil {
		return "", err
	}
	defer rows.Close()
	labels := map[string]string{"pending": "待整理", "organized": "已整理", "packed": "已入库", "error": "有错误"}
	var lines strings.Builder
	total, pending := 0, 0
	for rows.Next() {
		var gid, title, status string
		if err := rows.Scan(&gid, &title, &status); err != nil {
			return "", err
		}
		total++
		if status == "pending" {
			pending++
		}
		action := "保留原资料"
		if addedByGID[gid] {
			action = "按文件夹名新建"
		}
		fmt.Fprintf(&lines, "\n· %s · %s · %s · %s", gid, cmp.Or(labels[status], status), action, title)
	}
	if err := rows.Err(); err != nil || total == 0 {
		return "", err
	}
	return fmt.Sprintf("EhViewer 导出库缺少 %d 本漫画的下载记录，其中 %d 本待整理。%s", total, pending, lines.String()), nil
}

type galleryWriter interface {
	Exec(string, ...any) (sql.Result, error)
}

func importGallery(tx galleryWriter, gid, source, title string, g *gallery) (bool, error) {
	now := timestamp()
	if g != nil && g.title != "" {
		title = g.title
	}
	inserted, err := tx.Exec(`INSERT INTO manga(gid,title,source_path,status,created_at,updated_at)
   VALUES(?,?,?,'pending',?,?) ON CONFLICT(gid) DO NOTHING`, gid, title, source, now, now)
	if err != nil {
		return false, err
	}
	count, err := inserted.RowsAffected()
	if err != nil {
		return false, err
	}
	if g == nil {
		if count == 0 {
			_, err = tx.Exec("UPDATE manga SET source_path=?, updated_at=? WHERE gid=? AND source_path<>?", source, now, gid, source)
		}
		return count > 0, err
	}
	// An omitted field in a minimal export carries no update. Preserve
	// explicit NULLs from a full export and avoid bumping unchanged rows.
	_, err = tx.Exec(`UPDATE manga SET source_path=?1,token=CASE WHEN ?9 THEN token ELSE ?2 END,
   title=coalesce(nullif(?3,''),title), title_japanese=coalesce(nullif(?4,''),title_japanese),
   category=CASE WHEN ?10 THEN category ELSE nullif(?5,'') END,
   language=coalesce(nullif(?6,''),language), updated_at=?7
   WHERE gid=?8 AND (source_path IS NOT ?1 OR (NOT ?9 AND token IS NOT ?2) OR
   (?3<>'' AND title IS NOT ?3) OR (?4<>'' AND title_japanese IS NOT ?4) OR
   (NOT ?10 AND category IS NOT nullif(?5,'')) OR (?6<>'' AND language IS NOT ?6))`,
		source, g.token, g.title, g.japanese, g.category, g.language, now, gid, g.keepToken, g.keepCategory)
	if err != nil {
		return false, err
	}
	for _, k := range g.tags {
		if _, err := tx.Exec(`INSERT INTO tag_definitions(namespace,name,source,created_at,updated_at)
     VALUES(?,?,'ehtagtranslation',?,?) ON CONFLICT(namespace,name) DO NOTHING`, k.Namespace, k.Name, now, now); err != nil {
			return false, err
		}
		if _, err := tx.Exec(`INSERT INTO tags(manga_gid,tag_def_id,origin,created_at)
     SELECT ?1,id,'ehviewer',?2 FROM tag_definitions d WHERE namespace=?3 AND name=?4
     AND NOT EXISTS(SELECT 1 FROM tags WHERE manga_gid=?1 AND tag_def_id=d.id)`, gid, now, k.Namespace, k.Name); err != nil {
			return false, err
		}
	}
	return count > 0, nil
}
