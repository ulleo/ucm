// Package remote exposes the desktop Viewer settings and the authenticated
// HTTPS endpoint. Its configuration belongs to this computer, not a library.
package remote

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/ulleo/ucm/internal/library"
	"github.com/ulleo/ucm/internal/safepath"
	"golang.org/x/crypto/argon2"
)

type Options struct {
	StateDir      string
	Books         *library.Service
	ComputerName  string
	Version       string
	APK, Manifest []byte
	PickAPK       func() (string, error)
	Interfaces    func() []Interface
	Publish       func(Interface, string, int) (func(), error)
	StopMonitor   func()
	// Seal and Open use the current user's credential store.
	Seal, Open func([]byte) ([]byte, error)
}

type State struct {
	Enabled      bool                    `json:"enabled"`
	Running      bool                    `json:"running"`
	HasPassword  bool                    `json:"hasPassword"`
	Status       string                  `json:"status"`
	ComputerName string                  `json:"computerName"`
	Code         string                  `json:"code"`
	Networks     []Network               `json:"networks"`
	Devices      []Device                `json:"devices"`
	APK          *Package                `json:"apk"`
	Bindings     []library.ViewerBinding `json:"bindings"`
}

type config struct {
	Enabled        bool
	Salt, Verifier []byte
	Root, Sealed   []byte
	Networks       map[string]bool
	Port           int
	Grants         []grant
}

type Service struct {
	mu       sync.Mutex
	options  Options
	cfg      config
	failure  error
	closed   bool
	identity *identity
	links    map[Interface]*link
	problem  string
	access   map[string]*access
	loginMu  sync.Mutex
	failures int
	retryAt  time.Time
	apk      *Package
	quit     chan struct{}
	viewer   *library.Viewer
}

func New(options Options) *Service {
	s := &Service{options: options, links: make(map[Interface]*link), access: make(map[string]*access)}
	s.failure = s.load()
	s.apk = verifyPackage(options.APK, options.Manifest)
	for _, grant := range s.cfg.Grants {
		s.authorize(grant)
	}
	s.restore()
	if s.options.Interfaces != nil {
		s.quit = make(chan struct{})
		if s.cfg.Enabled {
			s.mu.Lock()
			s.refresh()
			s.mu.Unlock()
		}
		go s.monitor()
	}
	return s
}

func (s *Service) load() error {
	if s.options.Books != nil && s.viewer == nil {
		dir, err := safepath.Physical(s.options.StateDir)
		if err != nil {
			return err
		}
		v, err := library.NewViewer(s.options.Books, dir)
		if err != nil {
			return err
		}
		s.options.StateDir = dir
		s.viewer = v
	}
	path := filepath.Join(s.options.StateDir, "remote.json")
	file, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || !file.Mode().IsRegular() {
		return errors.New("远程阅读设置不可用，请检查后重试")
	}
	data, err := os.ReadFile(path)
	var cfg config
	if err != nil || json.Unmarshal(data, &cfg) != nil {
		return errors.New("无法读取远程阅读设置，请检查设置文件后重试")
	}
	// The user may have picked networks while the service was still off.
	empty := !cfg.Enabled && len(cfg.Salt) == 0 && len(cfg.Verifier) == 0 && len(cfg.Grants) == 0
	if !empty && (len(cfg.Salt) != 16 || len(cfg.Verifier) != 32) ||
		(cfg.Enabled || len(cfg.Grants) != 0) && (len(cfg.Root) == 0 || len(cfg.Sealed) == 0) {
		return errors.New("远程阅读授权信息不完整，请检查设置文件后重试")
	}
	s.cfg = cfg
	return nil
}

func (s *Service) save(next config) error {
	if s.failure != nil {
		return s.failure
	}
	if s.closed {
		return errors.New("正在退出")
	}
	if s.viewer != nil {
		if err := s.viewer.CheckDirectory(); err != nil {
			return err
		}
	}
	dir := s.options.StateDir
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".remote-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(next)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(f.Name(), filepath.Join(dir, "remote.json"))
	}
	if err == nil {
		s.cfg = next
	}
	return err
}

func (s *Service) State() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state()
}

func (s *Service) Reuse(id string) (State, error) {
	s.mu.Lock()
	v := s.viewer
	s.mu.Unlock()
	if v == nil {
		return State{}, errors.New("请先打开工作库")
	}
	if err := v.Reuse(id); err != nil {
		return State{}, err
	}
	return s.State(), nil
}

func (s *Service) Retry() (State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failure != nil {
		s.invalidate()
		s.cfg = config{}
		s.identity = nil
		s.failure = s.load()
		for _, g := range s.cfg.Grants {
			s.authorize(g)
		}
	}
	for _, l := range s.links {
		if l.Issue != "" {
			l.stop()
		}
	}
	s.restore()
	return s.state(), nil
}

func (s *Service) state() State {
	out := State{Enabled: s.cfg.Enabled, HasPassword: len(s.cfg.Verifier) != 0, Status: "已关闭", ComputerName: s.options.ComputerName, Code: checksum(s.cfg.Root)}
	out.Networks = s.refresh()
	out.APK = s.apk
	out.Bindings = []library.ViewerBinding{}
	bookStatus := "等待打开工作库"
	if s.viewer != nil && len(s.cfg.Root) > 0 {
		if current, bindings, ok := s.viewer.DesktopState(); ok {
			out.Bindings = bindings
			if current.WorkspaceID != "" {
				bookStatus = "运行中"
			}
		} else {
			bookStatus = "工作库正忙"
		}
	}
	out.Devices = make([]Device, 0, len(s.cfg.Grants))
	for _, g := range s.cfg.Grants {
		out.Devices = append(out.Devices, g.Device)
	}
	if s.cfg.Enabled {
		out.Status = "等待允许网络"
		if len(out.Networks) == 0 {
			out.Status = "没有可用网络，请连接网络后重试"
		}
		for _, network := range out.Networks {
			if network.Issue != "" {
				out.Status = network.Issue
			}
			if network.Address != "" {
				out.Running = true
			}
		}
		if out.Running {
			out.Status = bookStatus
		}
		if s.problem != "" {
			out.Status = s.problem
		}
	}
	if s.failure != nil {
		out.Status = s.failure.Error()
	}
	return out
}

func verify(password string, salt []byte) []byte {
	return argon2.IDKey([]byte(password), salt, 2, 19*1024, 1, 32)
}

func (s *Service) SetPassword(password string) (State, error) {
	if strings.TrimSpace(password) == "" || len(password) > 256 {
		return State{}, errors.New("请输入非空密码，最多 256 个 UTF-8 字节")
	}
	salt := make([]byte, 16)
	rand.Read(salt)
	hash := verify(password, salt)
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.cfg
	next.Salt, next.Verifier = salt, hash
	next.Grants = nil
	if err := s.save(next); err != nil {
		return State{}, err
	}
	s.invalidate()
	s.failures, s.retryAt = 0, time.Time{}
	return s.state(), nil
}

func (s *Service) SetEnabled(enable bool) (State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if enable && len(s.cfg.Verifier) == 0 {
		return State{}, errors.New("请先设置访问密码")
	}
	next := s.cfg
	changed := next.Enabled != enable
	next.Enabled = enable
	if enable && len(next.Root) == 0 {
		id, err := generateIdentity()
		if err != nil {
			return State{}, err
		}
		next.Root = id.root.Raw
		next.Sealed, err = id.seal(s.options)
		if err != nil {
			return State{}, err
		}
		s.identity = id
	}
	if !enable {
		s.stop()
	}
	if err := s.save(next); err != nil {
		if !enable {
			s.failure = err
		}
		return State{}, err
	}
	if changed && s.viewer != nil {
		s.viewer.Restart()
	}
	s.restore()
	return s.state(), nil
}

func (s *Service) ServiceShutdown() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	if s.quit != nil {
		close(s.quit)
	}
	s.invalidate()
	s.stop()
	if s.options.StopMonitor != nil {
		s.options.StopMonitor()
	}
	return nil
}
