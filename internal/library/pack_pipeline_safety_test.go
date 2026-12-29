package library

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ulleo/ucm/internal/cbz"
)

// Request order matters at the group boundary, independently of scan order.
func pipelineBookOrder(n int) []string {
	gids := make([]string, n)
	for i := range gids {
		gids[i] = fmt.Sprintf("ehv:%d", i+1)
	}
	return gids
}

func checkPipelineArchives(t *testing.T, db *sql.DB, p Paths, books, extraFiles int, overrides map[int]string) {
	t.Helper()
	lib, err := cbz.NewLibrary(db, p.Kavita)
	if err != nil {
		t.Fatal(err)
	}
	wantFiles := extraFiles
	for i, gid := range pipelineBookOrder(books) {
		name, ok := overrides[i+1]
		if !ok {
			name = fmt.Sprintf("Book%d.cbz", i+1)
		}
		book, err := cbz.Load(db, gid)
		if err != nil {
			t.Fatal(err)
		}
		if name == "" {
			if book.Status != "organized" || book.PackedPath != "" {
				t.Errorf("%s 失败后仍登记为 %s %q", gid, book.Status, book.PackedPath)
			}
			continue
		}
		wantFiles++
		if book.Status != "packed" || book.PackedPath != "Artist/"+name {
			t.Errorf("%s 登记为 %s %q，预期入库 %q", gid, book.Status, book.PackedPath, name)
		}
		if err := lib.Verify(book); err != nil {
			t.Errorf("%s 核验失败：%v", gid, err)
		}
	}
	files, err := os.ReadDir(filepath.Join(p.Kavita, "Artist"))
	if err != nil || len(files) != wantFiles {
		t.Errorf("临时件残留或目标错误，预期 %d 个文件，实际 %v %v", wantFiles, files, err)
	}
}

func TestPackPipelineRechecksStagedBooksAfterRollbackAndTrigger(t *testing.T) {
	s := benchmarkLibrary(t, sampleBooks(t, 20), 20)
	err := WithWritable(s, func(pool *sql.DB, p Paths) error {
		_, err := pool.Exec(`CREATE TRIGGER reject BEFORE UPDATE OF packed_path ON manga WHEN NEW.gid='ehv:15'
 BEGIN SELECT RAISE(ABORT,'reject'); END;
 CREATE TRIGGER revise AFTER UPDATE OF packed_path ON manga WHEN NEW.gid='ehv:16'
 BEGIN
 UPDATE manga SET notes='新说明' WHERE gid='ehv:17';
 INSERT INTO manga(gid,title,source_path,packed_path,status,created_at,updated_at)
 VALUES('ehv:21','Other','','Artist/Book18.cbz','organized',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP);
 END;`)
		if err != nil {
			return err
		}
		disk := packStorage{Link: func(dir *os.Root, from, to string) error {
			if to == "Book16.cbz" {
				// An external copy claims a third name without changing SQLite.
				if err := copyVerified(filepath.Join(dir.Name(), "Book1.cbz"), filepath.Join(dir.Name(), "Book19.cbz")); err != nil {
					return err
				}
			}
			return dir.Link(from, to)
		}}
		var metrics packMetrics
		// The repeated GID must wait for its first publication, then skip.
		gids := append(pipelineBookOrder(20), "ehv:16")
		r, err := disk.runBatch(pool, p, func(int, int, string) {}, gids, false, func(m packMetrics) { metrics = m })
		if err != nil || r.Success != 19 || r.Skipped != 1 || r.Failed != 1 || len(r.Errors) != 1 || !strings.Contains(r.Errors[0], "ehv:15") ||
			!strings.Contains(r.Errors[0], "reject") || len(r.Warnings) != 0 {
			return fmt.Errorf("应仅回滚第 15 本并跳过重复的第 16 本，结果 %+v %v", r, err)
		}
		if metrics.Replanned != 3 {
			t.Errorf("应只重排第 17 至 19 本，实际重排 %d 本", metrics.Replanned)
		}
		folder := filepath.Join(p.Kavita, "Artist")
		if !sameContents(filepath.Join(folder, "Book1.cbz"), filepath.Join(folder, "Book19.cbz")) {
			t.Error("抢占目标的其他作品被覆盖")
		}
		checkPipelineArchives(t, pool, p, 20, 1, map[int]string{
			15: "", 18: "Book18 [ehv_18].cbz", 19: "Book19 [ehv_19].cbz",
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestPackPipelinePreservesEarlierFileBeforeSeriesDirectory(t *testing.T) {
	s := benchmarkLibrary(t, sampleBooks(t, 18), 18)
	err := WithWritable(s, func(pool *sql.DB, p Paths) error {
		// Opening the next group's first temp file too early would create
		// Artist/Book16.cbz as a directory before book 16 can claim it.
		_, err := pool.Exec(`INSERT INTO series(id,name,target_folder,created_at) VALUES(1,'Book16.cbz','Artist',CURRENT_TIMESTAMP);
 INSERT INTO manga_series VALUES('ehv:17',1,'1',0);
 UPDATE manga SET final_title='Book16' WHERE gid='ehv:18'`)
		if err != nil {
			return err
		}
		r, err := packBatch(pool, p, func(int, int, string) {}, pipelineBookOrder(18))
		if err != nil || r.Success != 17 || r.Failed != 1 || len(r.Errors) != 1 || !strings.Contains(r.Errors[0], "ehv:17") {
			return fmt.Errorf("应仅第 17 本路径冲突，结果 %+v %v", r, err)
		}
		checkPipelineArchives(t, pool, p, 18, 0, map[int]string{17: "", 18: "Book16 [ehv_18].cbz"})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Book 3 needs the same writers that are preparing the next group.
// The missing source of book 17 must only fail when its own turn arrives.
func TestPackPipelineReplanWhileNextGroupWrites(t *testing.T) {
	const total = 32
	s := benchmarkLibrary(t, sampleBooks(t, total), total)
	err := WithWritable(s, func(pool *sql.DB, p Paths) error {
		_, err := pool.Exec(`UPDATE manga SET source_path=? WHERE gid='ehv:17';
 CREATE TRIGGER revise_current AFTER UPDATE OF packed_path ON manga WHEN NEW.gid='ehv:2'
 BEGIN UPDATE manga SET notes='修改后' WHERE gid='ehv:3'; END;`, filepath.Join(p.Download, "missing"))
		if err != nil {
			return err
		}
		var m packMetrics
		disk := packStorage{Progress: s.tasks.UpdatePack}
		r, err := disk.runBatch(pool, p, func(int, int, string) {}, pipelineBookOrder(total), false, func(metrics packMetrics) { m = metrics })
		if err != nil || r.Success != total-1 || r.Failed != 1 || len(r.Errors) != 1 || !strings.HasPrefix(r.Errors[0], "ehv:17：") ||
			m.Prefetched != total-1 || m.Replanned != 1 || m.Failures["write"] != 1 {
			return fmt.Errorf("预写失败应与当前组重新打包分开处理：%+v %+v %v", r, m, err)
		}
		checkPipelineArchives(t, pool, p, total, 0, map[int]string{17: ""})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// While publishing, an earlier book may need its fallback name or a new
// title. The next group must not make a series directory in either place.
func TestPackPipelineDoesNotClaimReplannedFilename(t *testing.T) {
	for _, tc := range []struct {
		series, trigger string
		renamed         int
	}{
		{"Later.cbz", "UPDATE manga SET final_title='Later' WHERE gid='ehv:3'", 3},
		{"Book16 [ehv_16].cbz", "INSERT INTO manga(gid,title,source_path,packed_path,status,created_at,updated_at) VALUES('ehv:18','占用','','Artist/Book16.cbz','organized',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)", 16},
	} {
		t.Run(tc.series, func(t *testing.T) {
			s := benchmarkLibrary(t, sampleBooks(t, 17), 17)
			err := WithWritable(s, func(pool *sql.DB, p Paths) error {
				if _, err := pool.Exec(`INSERT INTO series(id,name,target_folder,created_at) VALUES(1,?,'Artist',CURRENT_TIMESTAMP)`, tc.series); err != nil {
					return err
				}
				if _, err := pool.Exec(`INSERT INTO manga_series VALUES('ehv:17',1,'1',0);
 CREATE TRIGGER revise AFTER UPDATE OF packed_path ON manga WHEN NEW.gid='ehv:2' BEGIN ` + tc.trigger + `; END;`); err != nil {
					return err
				}
				r, err := packBatch(pool, p, func(int, int, string) {}, pipelineBookOrder(17))
				if err != nil || r.Success != 16 || len(r.Errors) != 1 || !strings.HasPrefix(r.Errors[0], "ehv:17：") {
					return fmt.Errorf("前组改名后应仅第 17 本失败，实际成功 %d 本，错误 %v %v", r.Success, r.Errors, err)
				}
				var rel string
				if err := pool.QueryRow("SELECT packed_path FROM manga WHERE gid=?", fmt.Sprintf("ehv:%d", tc.renamed)).Scan(&rel); err != nil {
					return err
				}
				if rel != "Artist/"+tc.series {
					return fmt.Errorf("前组应优先取得 %q，实际 %q", tc.series, rel)
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}
