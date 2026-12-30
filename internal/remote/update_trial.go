package remote

import (
	"errors"
	"io"
	"os"
	"sync"

	"github.com/ulleo/ucm/internal/library"
)

// Only the local test channel reads this directory. The signed manifest is
// swapped last, so a reader can never combine two builds.
type trialSource struct {
	dir  string
	read sync.Mutex
	// Protected by viewerUpdates.mu. Never wait for file I/O under that lock.
	enabled bool
	status  string
	apk     *viewerAPK
}

func (s *Service) SetViewerTrials(enabled bool) (State, error) {
	s.mu.Lock()
	if enabled && (s.options.TrialDir == "" || s.updates.source.pin == "" || s.settings == nil) {
		s.mu.Unlock()
		return State{}, errors.New("当前版本无法提供本机试用版")
	}
	next := s.cfg
	next.ViewerTrials = enabled
	err := s.save(next)
	if err == nil {
		s.updates.setTrials(enabled)
	}
	s.mu.Unlock()
	if err != nil {
		return State{}, err
	}
	return s.State(), nil
}

func (u *viewerUpdates) setTrials(enabled bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.trial.enabled = enabled && u.cache != nil && u.trial.dir != ""
	if !u.trial.enabled {
		u.trial.apk, u.trial.status = nil, ""
	}
}

func (u *viewerUpdates) chosenLocked() *viewerAPK {
	if t := u.trial.apk; u.trial.enabled && t != nil && u.current != nil && t.VersionCode > u.current.VersionCode {
		return t
	}
	return u.current
}

func (u *viewerUpdates) selected() *viewerAPK {
	u.published()
	u.refreshTrial()
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.chosenLocked()
}

// A new check or export sees a build immediately. The desktop status poll
// uses this same path, without a timer, file watcher or GitHub access.
func (u *viewerUpdates) refreshTrial() {
	u.trial.read.Lock()
	defer u.trial.read.Unlock()
	u.mu.Lock()
	if !u.trial.enabled || u.closed {
		u.mu.Unlock()
		return
	}
	previous, pin := u.trial.apk, u.source.pin
	u.mu.Unlock()
	apk, err := readTrial(u.trial.dir, pin, previous)
	u.mu.Lock()
	defer u.mu.Unlock()
	if !u.trial.enabled || u.closed {
		return
	}
	u.trial.apk = apk
	switch {
	case errors.Is(err, os.ErrNotExist):
		u.trial.status = "等待本机试用包，当前提供公开版。"
	case err != nil:
		u.trial.status = "无法核验本机试用包，当前提供公开版。"
	case u.chosenLocked() != apk:
		u.trial.status = "本机试用包不比公开版新，当前提供公开版。"
	default:
		u.trial.status = "正在提供本机试用版。"
	}
}

func readTrial(dir, pin string, previous *viewerAPK) (*viewerAPK, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	data, err := trialFile(root, "current.json", library.MaxViewerManifestSize)
	if err != nil {
		return nil, err
	}
	p := verifiedPackage(data, pin, false, true)
	if p == nil {
		return nil, errRelease
	}
	if previous != nil && previous.Package == *p {
		return previous, nil
	}
	apk, err := trialFile(root, p.SHA256+".apk", int64(p.Size))
	if err != nil || !p.matches(apk) {
		return nil, errRelease
	}
	return &viewerAPK{Package: *p, data: apk}, nil
}

func trialFile(root *os.Root, name string, maxBytes int64) ([]byte, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() < 1 || info.Size() > maxBytes {
		return nil, errRelease
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) || opened.Size() != info.Size() {
		return nil, errRelease
	}
	b := make([]byte, info.Size())
	_, err = io.ReadFull(f, b)
	return b, err
}
