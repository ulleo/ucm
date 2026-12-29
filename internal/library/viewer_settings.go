package library

import (
	"crypto/rand"
	"encoding/json"
	"errors"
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
	writeMu   sync.Mutex
	base      string
	identity  os.FileInfo
}

var errViewerDirectory = errors.New("远程阅读设置目录已更换。")

func NewViewerSettings(path string) (*ViewerSettings, error) {
	dir, err := safepath.Physical(path)
	if err != nil {
		return nil, err
	}
	d := &ViewerSettings{dir: dir, base: dir}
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
	return d, nil
}

func (d *ViewerSettings) CheckDirectory() error {
	if dir, err := safepath.Physical(d.dir); err != nil || dir != d.dir {
		return errViewerDirectory
	}
	if sources := d.protected.Load(); sources != nil {
		_, err := sources.check(d.dir)
		return err
	}
	return nil
}

func (d *ViewerSettings) verified(root *os.Root) bool {
	info, err := root.Stat(".")
	return err == nil && os.SameFile(info, d.identity) && sameDirectory(root, d.base) && d.CheckDirectory() == nil
}

func (d *ViewerSettings) open() (*os.Root, error) {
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

func (d *ViewerSettings) SaveRemote(config any) error {
	return d.saveJSON("remote.json", config)
}

func (d *ViewerSettings) saveJSON(name string, value any) error {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()
	root, err := d.open()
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
	if err == nil {
		err = json.NewEncoder(f).Encode(value)
	}
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	if !d.verified(root) || !ownsTemp() {
		return errViewerDirectory
	}
	return root.Rename(tmp, name)
}
