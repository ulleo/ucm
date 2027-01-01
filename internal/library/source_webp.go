package library

import (
	"archive/zip"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"

	"github.com/ulleo/ucm/internal/local"
	"github.com/ulleo/ucm/internal/pagecodec"
	"github.com/ulleo/ucm/internal/tasks"
)

type sourceWebPBook struct {
	gid    string
	src    local.Source
	record local.Record
}

// Capture the accepted source links after reconciliation. Never follow an
// old download path, guess a local book's scope, or fall back to its CBZ.
func sourceWebPBooks(tx *sql.Tx, folders []scanFolder) ([]sourceWebPBook, error) {
	downloads := make(map[string]string, len(folders))
	for _, f := range folders {
		downloads[f.gid] = f.path
	}
	sources, err := readLocalSources(tx)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]local.Source, len(sources))
	for _, src := range sources {
		byID[src.ID] = src
	}
	rows, err := tx.Query(`SELECT m.gid, m.source_path, coalesce(c.value,'')
 FROM manga m LEFT JOIN config c ON c.key=?||m.gid
 WHERE m.source_path<>'' AND (m.gid GLOB 'ehv:*' OR m.gid GLOB 'local:*')
 ORDER BY m.gid`, localBookKey)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var books []sourceWebPBook
	for rows.Next() {
		var b sourceWebPBook
		var path, data string
		if err := rows.Scan(&b.gid, &path, &data); err != nil {
			return nil, err
		}
		if strings.HasPrefix(b.gid, "ehv:") {
			if downloads[b.gid] == path {
				b.src.Root = path
				b.record = local.Record{Path: ".", Kind: "dir"}
			}
		} else if json.Unmarshal([]byte(data), &b.record) == nil && b.record.SourceID != "" {
			src := byID[b.record.SourceID]
			if src.Disabled {
				continue
			}
			if filepath.Join(src.Root, filepath.FromSlash(b.record.Path)) == path {
				b.src = src
			}
		}
		books = append(books, b)
	}
	return books, rows.Err()
}

type sourceCheck struct {
	checked, damaged int
	errors, warnings []string
}

func inspectSourceWebP(db *sql.DB, books []sourceWebPBook, report tasks.Report, result *tasks.Result) error {
	summary := &tasks.SourceWebPResult{}
	result.SourceWebP = summary
	report(0, len(books), "正在检查原件 WebP")
	checks := make([]sourceCheck, len(books))
	jobs := make(chan int)
	var wg sync.WaitGroup
	var mu sync.Mutex
	done := 0
	for range min(len(books), pagecodec.Parallelism()) {
		wg.Go(func() {
			for i := range jobs {
				checks[i] = books[i].inspect()
				mu.Lock()
				done++
				report(done, len(books), "正在检查原件 WebP · "+books[i].gid)
				mu.Unlock()
			}
		})
	}
	for i := range books {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	// Merge in book and reading order regardless of worker completion order.
	for i, c := range checks {
		summary.Checked += c.checked
		summary.Damaged += c.damaged
		summary.Unverified += len(c.warnings)
		for _, reason := range c.errors {
			result.Errors = append(result.Errors, books[i].gid+"："+reason)
		}
		result.Warnings = append(result.Warnings, c.warnings...)
	}
	return inTransaction(db, func(tx *sql.Tx) error {
		previous, err := issueGIDs(tx, issueWebP)
		if err != nil {
			return err
		}
		for i, c := range checks {
			gid := books[i].gid
			// An unreadable source or even one unchecked page cannot
			// establish that all previously damaged pages are repaired.
			if len(c.errors) == 0 && (!previous[gid] || len(c.warnings) > 0) {
				continue
			}
			if err := setBookIssue(tx, gid, issueWebP, strings.Join(c.errors, "\n")); err != nil {
				return err
			}
		}
		return nil
	})
}

func (b sourceWebPBook) inspect() (c sourceCheck) {
	if !filepath.IsAbs(b.src.Root) {
		c.warnings = []string{b.gid + "：原件未核验，来源不可用或关联不唯一。"}
		return
	}
	pages, err := local.OpenPages(b.src, b.record)
	if err != nil {
		c.warnings = []string{fmt.Sprintf("%s：原件未核验，无法读取图片列表：%v", b.gid, err)}
		return
	}
	defer pages.Close()
	if pages.Len() == 0 {
		c.warnings = []string{b.gid + "：原件未核验，来源不可用或没有可读取的图片。"}
	}
	for i := range pages.Len() {
		var ext string
		name, data, size, err := pages.InspectPage(i, imageBytes, func(p []byte) bool {
			ext = pagecodec.Extension(p)
			return ext == ".webp"
		})
		if err != nil && !errors.Is(err, zip.ErrChecksum) {
			c.warnings = append(c.warnings, fmt.Sprintf("%s：原件第 %d 页 %s 未核验，读取失败：%v", b.gid, i+1, name, err))
			continue
		}
		if !isWebPPage(name, ext) {
			continue
		}
		var warning string
		if errors.Is(err, zip.ErrChecksum) {
			err = errors.New("原件 ZIP 条目 CRC 校验失败")
		} else if size > imageBytes {
			err = pagecodec.CheckWebPHeader(data, uint64(size))
			warning = "超过深度扫描的 24 MiB 限制，仅检查文件头"
		} else {
			warning, err = pagecodec.CheckWebP(data)
		}
		if err != nil {
			c.damaged++
			c.errors = append(c.errors, fmt.Sprintf("原件第 %d 页 %s：%v", i+1, name, err))
		} else if warning != "" {
			c.warnings = append(c.warnings, fmt.Sprintf("%s：原件第 %d 页 %s 未核验：%s", b.gid, i+1, name, warning))
			continue
		}
		c.checked++
	}
	return
}
