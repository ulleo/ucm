package library

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/ulleo/ucm/internal/safepath"
)

// ViewerSettings shares a directory identity across device and library saves.
// Capture the closest existing ancestor even before the first write.
type ViewerSettings struct {
	dir       string
	protected atomic.Pointer[sourceSnapshot]
	rootMu    sync.Mutex
	base      string
	identity  os.FileInfo
	files     map[string]*viewerFile
}

type viewerFile struct {
	mu   sync.Mutex
	info os.FileInfo
	sum  [sha256.Size]byte
}

// Only the original service files existed in profiles eligible for migration.
var viewerFiles = [...]string{"libraries.json", "remote.json", viewerAPK, viewerPreviewAPK, viewerCheck}

const desktopClientFile = "desktop-client.json"

// Keep the immutable phone selection separate from the small per-book receipt
// log. The inactive slot can be written before switching the log atomically.
var syncFiles = [...]string{"eh-sync.json", "eh-selection-a.json", "eh-selection-b.json"}

const ehTransactionFile = "eh-transaction.json"

var viewerProfileFiles = append(append(viewerFiles[:], desktopClientFile, ehTransactionFile, ehExportFile), syncFiles[:]...)

func (d *ViewerSettings) LoadEHSync(slot int) ([]byte, error) {
	return d.load(syncFiles[slot])
}

func (d *ViewerSettings) SaveEHSync(slot int, data any) error {
	return d.saveJSON(syncFiles[slot], data)
}

var errViewerDirectory = errors.New("远程阅读设置目录已更换。")

func NewViewerSettings(path string) (*ViewerSettings, error) {
	dir, err := safepath.Physical(path)
	if err != nil {
		return nil, err
	}
	d := &ViewerSettings{dir: dir, base: dir, files: make(map[string]*viewerFile)}
	for _, name := range viewerProfileFiles {
		d.files[name] = new(viewerFile)
	}
	for {
		d.identity, err = os.Lstat(d.base)
		if !os.IsNotExist(err) || filepath.Dir(d.base) == d.base {
			break
		}
		d.base = filepath.Dir(d.base)
	}
	if err != nil || !d.identity.IsDir() {
		return nil, errViewerDirectory
	}
	// Windows Lstat may defer looking up the file ID until SameFile.
	// Pin it from an open directory now, before the first save can be delayed.
	root, err := os.OpenRoot(d.base)
	if err != nil {
		return nil, errViewerDirectory
	}
	defer root.Close()
	held, err := root.Stat(".")
	if err != nil || !os.SameFile(held, d.identity) || !sameDirectory(root, d.base) {
		return nil, errViewerDirectory
	}
	d.identity = held
	return d, nil
}

func checkViewerDatabase(dir, path string) error {
	if dir == "" || path == "" {
		return nil
	}
	physical, err := safepath.Physical(path)
	if err != nil {
		return err
	}
	for _, name := range viewerProfileFiles {
		if safepath.Overlaps(physical, filepath.Join(dir, name)) {
			return errors.New("工作库不能与远程阅读设置共用文件。")
		}
	}
	return nil
}

func (d *ViewerSettings) CheckDirectory() error {
	if dir, err := safepath.Physical(d.dir); err != nil || dir != d.dir {
		return errViewerDirectory
	}
	return d.CheckOutputDirectory(d.dir)
}

// CheckOutputDirectory also protects sources when the user requests a
// per-account login item outside the Viewer profile.
func (d *ViewerSettings) CheckOutputDirectory(path string) error {
	if sources := d.protected.Load(); sources != nil {
		_, err := sources.check(path)
		return err
	}
	return nil
}

func (d *ViewerSettings) verified(root *os.Root) bool {
	info, err := root.Stat(".")
	return err == nil && os.SameFile(info, d.identity) && sameDirectory(root, d.base) && d.CheckDirectory() == nil
}

// Once the final directory exists its identity is immutable. Only directory
// setup is shared: reading or syncing an APK must not lock the book records.
func (d *ViewerSettings) open(create bool) (*os.Root, error) {
	d.rootMu.Lock()
	if d.base == d.dir {
		d.rootMu.Unlock()
	} else {
		defer d.rootMu.Unlock()
		if !create {
			return nil, nil
		}
	}
	root, err := os.OpenRoot(d.base)
	if err != nil {
		return nil, err
	}
	if !d.verified(root) {
		root.Close()
		return nil, errViewerDirectory
	}
	if d.base == d.dir {
		return root, nil
	}
	rel, err := filepath.Rel(d.base, d.dir)
	if err != nil {
		root.Close()
		return nil, err
	}
	for _, part := range strings.Split(rel, string(os.PathSeparator)) {
		// Resume may have created the profile for diagnostics after startup.
		// Accept only an intermediate directory, subject to the same checks below.
		base := filepath.Join(d.base, part)
		if err := root.Mkdir(part, 0700); err != nil && (base == d.dir || !os.IsExist(err)) {
			root.Close()
			return nil, err
		}
		child, err := root.OpenRoot(part)
		root.Close()
		if err != nil {
			return nil, err
		}
		root = child
		info, err := root.Stat(".")
		if err != nil || !sameDirectory(root, base) || d.CheckDirectory() != nil {
			root.Close()
			return nil, errViewerDirectory
		}
		d.base, d.identity = base, info
	}
	return root, nil
}

var errViewerFile = errors.New("远程阅读设置文件已更换或损坏，请检查后重试。")

func (d *ViewerSettings) LoadRemote() ([]byte, error) {
	return d.load("remote.json")
}

// Keep the client credentials under the same directory and source protections
// as the server, even when no local workspace has been opened.
func LoadDesktopClient(books *Service) ([]byte, error) {
	v := books.viewer.Load()
	if v == nil {
		return nil, errViewerDirectory
	}
	return v.readFile(desktopClientFile, 64<<10, json.Valid)
}

func SaveDesktopClient(books *Service, data any) error {
	v := books.viewer.Load()
	if v == nil {
		return errViewerDirectory
	}
	return v.saveJSON(desktopClientFile, data)
}

func (d *ViewerSettings) load(name string) ([]byte, error) {
	return d.readFile(name, 0, json.Valid)
}

func (d *ViewerSettings) readFile(name string, limit int64, recognized func([]byte) bool) ([]byte, error) {
	known := d.files[name]
	known.mu.Lock()
	defer known.mu.Unlock()
	known.info = nil
	root, err := d.open(false)
	if err != nil || root == nil {
		return nil, err
	}
	defer root.Close()
	info, err := root.Lstat(name)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil || !info.Mode().IsRegular() || !singleLink(filepath.Join(d.dir, name), info) {
		return nil, errViewerFile
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return nil, errViewerFile
	}
	var data []byte
	if limit == 0 {
		data, err = io.ReadAll(f)
	} else {
		if opened.Size() > limit {
			return nil, errViewerFile
		}
		data = make([]byte, opened.Size())
		_, err = io.ReadFull(f, data)
	}
	if err != nil || !recognized(data) {
		return nil, errViewerFile
	}
	known.info, known.sum = opened, sha256.Sum256(data)
	return data, nil
}

// Only a previously loaded or published file may be replaced. Check its
// contents too, since writing another file in place preserves the file ID.
func (d *ViewerSettings) checkFile(root *os.Root, name string, known *viewerFile) error {
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Size() != known.info.Size() || !singleLink(filepath.Join(d.dir, name), info) || !os.SameFile(known.info, info) {
		return errViewerFile
	}
	f, err := root.Open(name)
	if err != nil {
		return err
	}
	hash := sha256.New()
	_, err = io.Copy(hash, io.LimitReader(f, info.Size()+1))
	f.Close()
	if err != nil || known.sum != [sha256.Size]byte(hash.Sum(nil)) {
		return errViewerFile
	}
	return nil
}

func (d *ViewerSettings) SaveRemote(config any) error {
	return d.saveJSON("remote.json", config)
}

func (d *ViewerSettings) saveJSON(name string, value any) error {
	return d.saveFile(name, func(w io.Writer) error { return json.NewEncoder(w).Encode(value) })
}

func (d *ViewerSettings) saveFile(name string, write func(io.Writer) error) error {
	known := d.files[name]
	known.mu.Lock()
	defer known.mu.Unlock()
	root, err := d.open(true)
	if err != nil {
		return err
	}
	defer root.Close()
	tmp := ".viewer-" + rand.Text()
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	created, err := f.Stat()
	ownsTemp := func() bool {
		info, err := root.Lstat(tmp)
		return err == nil && created != nil && os.SameFile(info, created)
	}
	defer func() {
		if ownsTemp() && d.verified(root) {
			_ = root.Remove(tmp)
		}
	}()
	hash := sha256.New()
	if err == nil {
		err = write(io.MultiWriter(f, hash))
	}
	if err == nil {
		err = f.Sync()
	}
	var written os.FileInfo
	if err == nil {
		written, err = f.Stat()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	exists := known.info != nil
	if exists {
		if err := d.checkFile(root, name, known); err != nil {
			return err
		}
	}
	if !d.verified(root) || !ownsTemp() {
		return errViewerDirectory
	}
	if exists {
		info, err := root.Lstat(name)
		if err != nil || !os.SameFile(info, known.info) {
			return errViewerFile
		}
		err = root.Rename(tmp, name)
		if err != nil {
			return err
		}
	} else if err := root.Link(tmp, name); err != nil {
		return err
	}
	known.info, known.sum = written, [sha256.Size]byte(hash.Sum(nil))
	return nil
}
