package library

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/ulleo/ucm/internal/tasks"
)

// The first commit must not wait for planning the next group. Hold the
// second until every temporary file in the next group has received data.
func TestPackPipelineOverlapsOneGroup(t *testing.T) {
	const count = syncGroupSize*2 + 2
	for _, all := range []bool{false, true} {
		t.Run(fmt.Sprint("all=", all), func(t *testing.T) {
			s := benchmarkLibrary(t, sampleBooks(t, count), count)
			err := WithWritable(s, func(pool *sql.DB, p Paths) error {
				gids := pipelineBookOrder(count)
				if !all {
					slices.Reverse(gids)
				}
				folder := filepath.Join(p.Kavita, "Artist")
				var prev tasks.PackProgress
				var commits int
				var metrics packMetrics
				disk := packStorage{
					Progress: func(v tasks.PackProgress) {
						if v.Success != commits || v.Bytes < prev.Bytes || v.Fraction < prev.Fraction || v.Fraction >= 1 ||
							v.GroupDone > v.GroupSize || v.NextGroupDone > v.NextGroupSize || (v.NextGroupSize != 0 && v.Stage != "publishing") {
							t.Errorf("进度与提交不符：%+v → %+v，已提交 %d", prev, v, commits)
						}
						prev = v
					},
					Commit: func(tx *sql.Tx) error {
						base := commits / syncGroupSize * syncGroupSize
						if commits == base && prev.NextGroupSize != 0 {
							t.Errorf("首本不应等待下一组规划 %+v", prev)
						}
						if commits == base+1 && base+syncGroupSize < count {
							size := min(syncGroupSize, count-base-syncGroupSize)
							if prev.NextGroupSize != size {
								t.Errorf("第 %d 本提交时预期下一组有 %d 本，进度 %+v", commits+1, size, prev)
							} else {
								checkWritingGroup(t, folder, syncGroupSize-1+size)
							}
						}
						if err := tx.Commit(); err != nil {
							return err
						}
						commits++
						return nil
					},
				}
				r, err := disk.runBatch(pool, p, func(int, int, string) {}, gids, all, func(m packMetrics) { metrics = m })
				if err != nil || r.Success != count || commits != count || r.Failed != 0 || metrics.Bytes != prev.Bytes || metrics.Prefetched != count-1 {
					return fmt.Errorf("提交 %d 本，结果 %+v，汇总 %+v，进度 %+v，%v", commits, r, metrics, prev, err)
				}
				checkPipelineArchives(t, pool, p, count, 0, nil)
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestPackPipelineClearsOnlyResolvedIssuesWithoutLosingPrefetch(t *testing.T) {
	// Skip the first book, then commit a full group and prefetch the last book.
	const count = syncGroupSize + 2
	s := benchmarkLibrary(t, sampleBooks(t, count), count)
	gids := pipelineBookOrder(count)
	if _, err := s.Pack(gids[0]); err != nil {
		t.Fatal(err)
	}
	err := WithWritable(s, func(pool *sql.DB, p Paths) error {
		for _, gid := range gids[:2] {
			for _, kind := range []string{issuePack, issueArchive, issueTarget} {
				if err := setBookIssue(pool, gid, kind, "待核对"); err != nil {
					return err
				}
			}
		}
		var metrics packMetrics
		r, err := (packStorage{}).runBatch(pool, p, func(int, int, string) {}, gids, false, func(m packMetrics) { metrics = m })
		if err != nil || r.Skipped != 1 || r.Success != count-1 || metrics.Prefetched != count-2 {
			return fmt.Errorf("清除错误后未沿用打包计划：%+v %+v %v", r, metrics, err)
		}
		for _, gid := range gids[:2] {
			issues, err := bookIssues(pool, gid)
			if err != nil || len(issues) != 1 || issues[0].Kind != issueTarget {
				return fmt.Errorf("%s 应保留独立的目标盘点错误：%+v %v", gid, issues, err)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func checkWritingGroup(t *testing.T, folder string, want int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		files, err := os.ReadDir(folder)
		if err != nil {
			t.Fatal(err)
		}
		count, written := 0, 0
		for _, f := range files {
			if filepath.Ext(f.Name()) != ".tmp" {
				continue
			}
			// Read via a handle. On Windows the directory record can lag
			// behind writes until the final handle closes.
			file, err := os.Open(filepath.Join(folder, f.Name()))
			if err != nil {
				t.Fatal(err)
			}
			info, err := file.Stat()
			file.Close()
			if err != nil {
				t.Fatal(err)
			}
			count++
			if info.Size() > 0 {
				written++
			}
		}
		if count != want || time.Now().After(deadline) {
			t.Fatalf("应只提前写入一组，临时文件 %d，已有数据 %d，预期 %d", count, written, want)
		}
		if written == want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
}
