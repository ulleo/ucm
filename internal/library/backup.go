package library

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/ulleo/ucm/internal/safepath"
)

// Paths omits the local Cookie file and all network credentials from JSON.
// The source history is needed even when the last book under a root is gone.
type backupSettings struct {
	Paths     Paths    `json:"paths"`
	Delay     float64  `json:"delay"`
	Sources   []string `json:"protected_sources"`
	Downloads []string `json:"protected_downloads"`
	// v1 settings must round-trip without adding a field. A new archive
	// always includes this history, even when it is an empty array.
	LocalRoots []string `json:"protected_local_roots,omitzero"`
	Pending    []string `json:"pending_roots,omitempty"`
	// Decode only on explicit opt-in. Older readers and restores that skip
	// credentials can use the same two-entry v1 archive without a password.
	Cookie json.RawMessage `json:"encrypted_cookie,omitempty"`
}

type BackupPreview struct {
	Paths       Paths          `json:"paths"`
	Total       int            `json:"total"`
	Delay       float64        `json:"delay"`
	Fingerprint string         `json:"fingerprint"`
	Current     *CurrentBackup `json:"current,omitempty"`
	HasCookie   bool           `json:"has_cookie,omitempty"`
}

// Validate the archive before any path is resolved against this machine.
// In particular, do not reinterpret another OS's absolute paths as relative.
func (a *backupArchive) locations() (map[string]location, error) {
	p := a.settings.Paths
	if p.Database == "" || a.settings.Delay < 0 {
		return nil, invalidBackup
	}
	for _, paths := range [][]string{
		{p.Database, p.Download, p.Export, p.Kavita, p.Translations},
		a.settings.Sources, a.settings.Downloads, a.settings.LocalRoots, a.settings.Pending,
	} {
		for _, path := range paths {
			if path != "" && !filepath.IsAbs(path) {
				return nil, errors.New("备份中的路径不适用于本机系统。")
			}
		}
	}
	if err := checkSchema(a.db, false); err != nil {
		return nil, err
	}
	return checkLocations(a.db)
}

func (s *Service) ExportBackup(directory string) (string, error) {
	return s.exportTo(directory, "")
}

func (s *Service) ExportBackupWithCookie(directory, password string) (string, error) {
	if strings.TrimSpace(password) == "" {
		return "", errors.New("请设置 Cookie 备份密码。")
	}
	return s.exportTo(directory, password)
}

func (s *Service) exportTo(directory, password string) (string, error) {
	if err := s.lockWrite(); err != nil {
		return "", err
	}
	defer s.unlockWrite()
	dir, err := safepath.ResolveExisting(directory)
	if err != nil || directory == "" {
		return "", errors.New("请选择已有的备份目录。")
	}
	return s.exportBackup(filepath.Join(dir, "ucm-"+time.Now().Format("20060102-150405.000")+".ucm-backup"), password, nil)
}

// The caller holds the writer throughout export and any following replacement.
func (s *Service) exportBackup(path, password string, guard func(*os.Root) bool) (string, error) {
	if s.identity == nil {
		return "", errors.New("请先打开可写工作库。")
	}
	p := s.current
	dir := filepath.Dir(path)
	if err := isolate([]string{path}, append(s.outputs(p), s.webPBackup)...); err != nil || s.rejectWebPBackup(path) != nil {
		return "", errors.New("请将备份保存在书库和其他备份目录之外。")
	}
	// Do not use openWorking here. Export must never update the profile or
	// database. With the writer pinned, a clean single-file SQLite database
	// (no pending journal or WAL) is an exact, restorable snapshot.
	info, err := os.Lstat(p.Database)
	if err != nil || !info.Mode().IsRegular() || !os.SameFile(info, s.identity) {
		return "", errors.New("工作库文件已变化，请重新打开。")
	}
	original, err := s.inspect(p.Database, path)
	if err != nil {
		return "", err
	}
	aliases, err := s.snapshot(p).check(path)
	if err != nil {
		return "", err
	}
	s.remember(aliases...)
	settings := backupSettings{Paths: p, Delay: p.Network.Delay, Sources: slices.Sorted(maps.Keys(s.sources)),
		Downloads: s.downloads, LocalRoots: append([]string{}, s.localRoots...), Pending: s.pendingRoots}
	var cookie string
	if password != "" {
		cookie = networkCookie(p)
		if cookie == "" {
			return "", errors.New("没有可备份的 Cookie。请先在「网络与代理」中保存，或取消勾选加密导出。")
		}
		sum, err := digest(p.Database)
		if err != nil {
			return "", err
		}
		if err := settings.encryptCookie(cookie, password, fmt.Sprintf("%x", sum)); err != nil {
			return "", err
		}
	}
	input, err := os.Open(p.Database)
	if err != nil {
		return "", err
	}
	defer input.Close()
	if opened, err := input.Stat(); err != nil || !os.SameFile(info, opened) {
		return "", errors.New("工作库文件已变化，请重新打开。")
	}
	err = createBackupFile(path, dir, guard, func(out io.Writer) error {
		return writeBackupArchive(out, input, settings)
	}, func() error {
		a, err := openBackupArchive(path)
		if err != nil {
			return err
		}
		defer a.Close()
		after, err := a.locations()
		if err != nil {
			return err
		}
		if !maps.Equal(original, after) {
			return errors.New("备份中的作品与原件或 CBZ 路径不一致。")
		}
		if password != "" {
			if recovered, err := a.decryptCookie(password); err != nil || recovered != cookie {
				return errors.New("备份中的 Cookie 校验失败。")
			}
		}
		last, err := os.Lstat(p.Database)
		if err != nil || !os.SameFile(info, last) || last.Size() != info.Size() || last.ModTime() != info.ModTime() {
			return errors.New("导出期间工作库已变化，请重试。")
		}
		return nil
	}, nil)
	if err != nil {
		return "", fmt.Errorf("导出备份失败：%w", err)
	}
	return path, nil
}

// Only remove the file created by this attempt, using the same directory
// handle and identity even if the selected location changes during the copy.
func createBackupFile(path, dir string, guard func(*os.Root) bool, write func(io.Writer) error, verify func() error, activate func(*os.Root, os.FileInfo) error) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	name := filepath.Base(path)
	unchanged := func() bool {
		current, err := safepath.ResolveExisting(filepath.Dir(path))
		return err == nil && current == dir && sameDirectory(root, dir) && (guard == nil || guard(root))
	}
	if !unchanged() {
		return errors.New("目标目录已变化。")
	}
	info, err := writeExclusive(root, name, write)
	same := func() bool {
		last, err := root.Lstat(name)
		return err == nil && info != nil && os.SameFile(last, info)
	}
	if err == nil && (!same() || !unchanged()) {
		err = errors.New("目标文件或目录已变化。")
	}
	if err == nil {
		err = verify()
	}
	if err == nil && (!same() || !unchanged()) {
		return errors.New("校验期间文件或目录已变化。")
	}
	if err == nil && activate != nil {
		err = activate(root, info)
	}
	if err != nil && unchanged() && same() {
		_ = root.Remove(name)
	}
	return err
}

func writeExclusive(root *os.Root, name string, write func(io.Writer) error) (os.FileInfo, error) {
	f, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return nil, errors.New("无法创建文件，请选择可写目录和未占用的文件名。")
	}
	info, err := f.Stat()
	if err == nil {
		err = write(f)
	}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	return info, err
}

func (s *Service) PreviewBackup(path string) (BackupPreview, error) {
	a, err := openBackupArchive(path)
	if err != nil {
		return BackupPreview{}, err
	}
	defer a.Close()
	entries, err := a.locations()
	if err != nil {
		return BackupPreview{}, err
	}
	p := a.settings.Paths
	p.Database = suggestedCopy(filepath.Dir(s.settingsFile), time.Now())
	preview := BackupPreview{Paths: p, Total: len(entries), Delay: a.settings.Delay, Fingerprint: a.fingerprint,
		HasCookie: len(a.settings.Cookie) != 0}
	// A missing or damaged current catalog must never block recovery as a copy.
	if err := s.lockWrite(); err == nil {
		defer s.unlockWrite()
		preview.Current = s.currentBackup(a.fingerprint)
	}
	return preview, nil
}

// Preview never reserves a file. Import still uses exclusive creation in
// case the user changes the suggestion or another file appears meanwhile.
func suggestedCopy(dir string, now time.Time) string {
	base := filepath.Join(dir, "workspace-"+now.Format("20060102-150405"))
	path := base + ".db"
	for n := 2; ; n++ {
		if _, err := os.Lstat(path); err != nil {
			return path
		}
		path = fmt.Sprintf("%s-%d.db", base, n)
	}
}

func (s *Service) ImportBackup(path, fingerprint string, p Paths) (*Page, error) {
	return s.importBackup(path, fingerprint, "", p, "")
}

// OverwriteBackup accepts no destination from the window. Only the active
// writable file shown during preview can be replaced.
func (s *Service) OverwriteBackup(path, fingerprint, currentFingerprint string, p Paths) (*Page, error) {
	if currentFingerprint == "" {
		return nil, errors.New("覆盖仅适用于已确认的当前工作库，请重新选择备份。")
	}
	return s.importBackup(path, fingerprint, currentFingerprint, p, "")
}

func (s *Service) RestoreBackupWithCookie(path, fingerprint, currentFingerprint string, p Paths, password string) (*Page, error) {
	if strings.TrimSpace(password) == "" {
		return nil, errors.New("请输入 Cookie 备份密码，或跳过 Cookie 恢复。")
	}
	return s.importBackup(path, fingerprint, currentFingerprint, p, password)
}

func (s *Service) importBackup(path, fingerprint, currentFingerprint string, p Paths, password string) (*Page, error) {
	if currentFingerprint != "" && p.Database != "" {
		return nil, errors.New("覆盖不能指定其他工作库。")
	}
	if err := s.lockWrite(); err != nil {
		return nil, err
	}
	defer s.unlockWrite()
	s.autoCreate = false
	a, err := openBackupArchive(path)
	if err != nil {
		return nil, err
	}
	defer a.Close()
	if fingerprint == "" || a.fingerprint != fingerprint {
		return nil, errors.New("备份已变化，请重新选择并核对。")
	}
	original, err := a.locations()
	if err != nil {
		return nil, err
	}
	saved, err := s.savedPaths()
	if err != nil {
		return nil, err
	}
	var overwrite *overwriteTarget
	if currentFingerprint != "" {
		current := s.currentBackup(fingerprint)
		if current == nil || current.Fingerprint != currentFingerprint || saved.Database != s.current.Database {
			return nil, errChangedWorkspace
		}
		p.Database = filepath.Join(filepath.Dir(s.current.Database), ".ucm-restore-"+rand.Text()+".db")
		overwrite, err = s.pinOverwrite(current)
		if err != nil {
			return nil, err
		}
		defer overwrite.dir.Close()
	}
	if err := p.resolve(); err != nil {
		return nil, err
	}
	// Never allow the copy to masquerade as a SQLite journal of another
	// workspace, including the previously active or read-only catalog.
	if !strings.EqualFold(filepath.Ext(p.Database), ".db") {
		return nil, errors.New("请在「更多选项」为新工作库指定以 .db 结尾的文件名。")
	}
	p.Network, p.CookieFile = saved.Network, saved.CookieFile
	if password != "" {
		cookie, err := a.decryptCookie(password)
		if err != nil {
			return nil, err
		}
		p.Network.Cookie, p.CookieFile = cookie, ""
	}
	p.Network.Delay, p.DisableWebP = a.settings.Delay, a.settings.Paths.DisableWebP
	dir, err := safepath.ResolveExisting(filepath.Dir(p.Database))
	if err != nil {
		return nil, errors.New("新工作库的目录不可用，请在「更多选项」选择已有目录。")
	}
	if saved.Database != "" && saved.Database == s.current.Database {
		saved.Kavita = s.current.Kavita
	} else if saved.Database != "" {
		// Damage to the previous catalog must not prevent recovery into
		// the managed directory. A custom directory could be its CBZ root.
		if _, err := loadWorkspaceSettings(&saved); err != nil {
			managed, resolveErr := safepath.ResolveExisting(filepath.Dir(s.settingsFile))
			if resolveErr != nil || managed != dir {
				return nil, errors.New("无法核对原书库目录，请重新选择备份并保留默认恢复位置。")
			}
		}
	}
	if err := s.validatePaths(p); err != nil {
		return nil, err
	}
	// Changing the proposed library does not free either previous library
	// for database writes. Moved WebP backup trees retain their marker.
	if err := isolate([]string{p.Database}, path, saved.Database, p.Kavita, saved.Kavita,
		a.settings.Paths.Kavita, s.webPBackup); err != nil || s.rejectWebPBackup(p.Database) != nil {
		return nil, errors.New("请在「更多选项」为新工作库选择独立于原库、书库和转换备份的目录。")
	}

	// Collect the imported safety boundaries without adding unconfirmed roots
	// to the running application on failure. Never unpack before this check.
	history := &Service{}
	history.remember(a.settings.Sources...)
	history.downloads = includeDownloads(nil, a.settings.Downloads...)
	history.rememberLocals(a.settings.LocalRoots...)
	if a.settings.LocalRoots == nil {
		history.restoreLegacyLocals(a.settings.Sources, includeDownloads(slices.Clone(a.settings.Downloads), a.settings.Paths.Download))
	}
	history.pendingRoots = a.settings.Pending
	history.rememberConfig(a.settings.Paths)
	if _, err := history.protectSources(a.db, false); err != nil {
		return nil, err
	}
	outputs := s.outputs(p)
	if overwrite != nil {
		if err := s.checkOverwritePaths(path, overwrite.backup, p, a.settings.Paths); err != nil {
			return nil, err
		}
		outputs = append(outputs, s.current.Database, overwrite.backup)
	}
	aliases, err := history.snapshot(p).check(outputs...)
	if err != nil {
		return nil, err
	}
	history.remember(aliases...)
	var page *Page
	err = createBackupFile(p.Database, dir, nil, a.copyTo, func() error {
		restored, err := history.inspect(p.Database, outputs...)
		if err != nil || !maps.Equal(original, restored) {
			return errors.New("恢复校验失败，原工作库和备份已保留。")
		}
		// Older portable backups carry their preferences only in the manifest.
		// Newer ones can also override paths at preview time. Apply both to
		// the copy, leaving the selected backup and prior workspace intact.
		return configureWorkspaceCopy(p.Database, p, original, a.settings.Paths.Kavita)
	}, func(root *os.Root, created os.FileInfo) error {
		if overwrite != nil {
			if err := overwrite.saveBackup(s, history, p); err != nil {
				return fmt.Errorf("未能备份当前工作库，已取消覆盖。%w", err)
			}
		}
		// Stage the combined history until the profile has been published.
		originalHistory := s.sourceHistory
		// Only this host can establish ownership. A restored database has a
		// new identity, even when it will replace the original at the same
		// path. Mark shared references against the verified staging file,
		// without mutating the live map if publication rolls back.
		history.managedExports = maps.Clone(s.managedExports)
		history.noteExportUse(p)
		maps.Copy(history.sources, s.sources)
		history.downloads = includeDownloads(history.downloads, s.downloads...)
		history.rememberLocals(s.localRoots...)
		history.pendingRoots = append(history.pendingRoots, s.pendingRoots...)
		s.sourceHistory = history.sourceHistory
		var activateErr error
		if overwrite == nil {
			page, activateErr = s.activate(p, &p, nil)
		} else {
			page, activateErr = s.replaceWorkspace(p, a.fingerprint, root, created, overwrite)
		}
		if activateErr != nil {
			s.sourceHistory = originalHistory
			if v := s.viewer.Load(); v != nil {
				v.protect(s.current)
			}
			s.prepareLog(s.current)
		}
		return activateErr
	})
	return page, err
}
