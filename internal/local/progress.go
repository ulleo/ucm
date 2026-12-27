package local

import (
	"fmt"
	"os"
	"path"
	"strings"
	"time"

	"github.com/ulleo/ucm/internal/cbz"
)

type scanProgress struct {
	report                            func(current, total int, message string)
	current, total                    int
	directories, pages, books, reused int
	last                              time.Time
}

// Each child directory and ZIP is a unit, even if it contains no books.
// Loose root images are read together after the children. A merged root
// likewise stays in progress until its collected images have been read.
func rootUnits(entries []os.DirEntry, r Rule, rules RuleIndex) int {
	total := 0
	images := false
	for _, entry := range entries {
		name := entry.Name()
		switch {
		case hidden(name):
			continue
		case entry.IsDir():
			if child, _ := rules.lookup(name); child.Mode != "ignore" {
				total++
			}
		case !entry.Type().IsRegular():
			continue
		case r.Mode != "images" && strings.EqualFold(path.Ext(name), ".zip"):
			total++
		case r.Mode != "zip" && cbz.ImageName(name):
			images = true
		}
	}
	if images {
		total++
	}
	if r.Merge && total > 0 {
		return 1
	}
	return total
}

func (p *scanProgress) finishEntry(dir string, r Rule) {
	if p.report == nil || dir != "." || r.Merge {
		return
	}
	p.current++
	if p.current < p.total {
		p.emit(p.current == 1)
	}
}

func (p *scanProgress) emit(force bool) {
	if p.report == nil || !force && time.Since(p.last) < 125*time.Millisecond {
		return
	}
	p.last = time.Now()
	reused := ""
	if p.reused > 0 {
		reused = fmt.Sprintf(" · 复用 %d 页", p.reused)
	}
	p.report(p.current, p.total, fmt.Sprintf("根目录项 · 已读 %d 个目录、%d 页%s · 发现 %d 本", p.directories, p.pages-p.reused, reused, p.books))
}
