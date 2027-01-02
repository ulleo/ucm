// Package remote exposes the desktop Viewer settings and the authenticated
// HTTPS endpoint. Its configuration belongs to this computer, not a library.
package remote

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/ulleo/ucm/internal/library"
	"github.com/ulleo/ucm/internal/safepath"
	"golang.org/x/crypto/argon2"
)

type Options struct {
	StateDir        string
	TrialDir        string
	Books           *library.Service
	ComputerName    string
	Version         string
	APK, Manifest   []byte
	UpdateTransport http.RoundTripper
	PickAPK         func(filename string) (string, error)
	Interfaces      func() []Interface
	Publish         func(Interface, string, int) (func(), error)
	StopMonitor     func()
	LoginLaunch     bool
	SetLoginItem    func(bool, func(string) error) error
	ControlsChanged func()
	// Seal and Open use the current user's credential store.
	Seal, Open func([]byte) ([]byte, error)
}

type State struct {
	Background     bool                    `json:"background"`
	ColorTrayIcon  bool                    `json:"colorTrayIcon"`
	LoginStart     bool                    `json:"loginStart"`
	Enabled        bool                    `json:"enabled"`
	Running        bool                    `json:"running"`
	FixedPort      int                     `json:"fixedPort"`
	HasPassword    bool                    `json:"hasPassword"`
	Status         string                  `json:"status"`
	ComputerName   string                  `json:"computerName"`
	Code           string                  `json:"code"`
	Networks       []Network               `json:"networks"`
	Devices        []Device                `json:"devices"`
	APK            *Package                `json:"apk"`
	CanCheckUpdate bool                    `json:"canCheckUpdate"`
	CheckingUpdate bool                    `json:"checkingUpdate"`
	UpdateStatus   string                  `json:"updateStatus"`
	UseViewerProxy bool                    `json:"useViewerProxy"`
	ViewerTrials   bool                    `json:"viewerTrials"`
	TrialStatus    string                  `json:"trialStatus"`
	Bindings       []library.ViewerBinding `json:"bindings"`
}

type config struct {
	Background, LoginStart bool
	ColorTrayIcon          bool `json:"colorTrayIcon,omitempty"`
	UseViewerProxy         bool `json:"useViewerProxy"`
	ViewerTrials           bool `json:"viewerTrials"`
	Enabled                bool
	Salt, Verifier         []byte
	Root, Sealed           []byte
	Networks               map[string]bool
	Port                   int  // Last automatic choice, or the requested port when ManualPort is set.
	ManualPort             bool `json:"manualPort,omitempty"`
	Grants                 []grant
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
	updates  viewerUpdates
	receiver ehReceiver
	quit     chan struct{}
	viewer   *library.Viewer
	settings *library.ViewerSettings
}

func New(options Options) *Service {
	s := &Service{options: options, links: make(map[Interface]*link), access: make(map[string]*access)}
	s.failure = s.load()
	// A login task may outlive a disabled preference. Never restore the
	// identity, start listeners or open a window for a stale task.
	if options.LoginLaunch && (!s.cfg.Background || !s.cfg.LoginStart || s.failure != nil) {
		s.cfg = config{}
		s.closed = true
		if options.StopMonitor != nil {
			options.StopMonitor()
		}
		return s
	}
	s.receiver.init(s)
	s.updates.trial.dir = options.TrialDir
	s.updates.init(options, s.settings)
	s.updates.setProxy(s.cfg.UseViewerProxy)
	s.updates.setTrials(s.cfg.ViewerTrials && s.failure == nil)
	for _, grant := range s.cfg.Grants {
		s.authorize(grant)
	}
	s.restore()
	s.updates.automatic(s.cfg.Enabled && s.failure == nil, time.Now())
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
		s.settings = v.ViewerSettings
	}
	if s.settings == nil {
		var err error
		s.settings, err = library.NewViewerSettings(s.options.StateDir)
		if err != nil {
			return err
		}
	}
	data, err := s.settings.LoadRemote()
	if err != nil || data == nil {
		return err
	}
	var loaded struct {
		config
		Enabled *bool
	}
	if json.Unmarshal(data, &loaded) != nil || loaded.Enabled == nil ||
		loaded.ManualPort && (loaded.Port < 1 || loaded.Port > 65535) {
		return errors.New("无法读取远程阅读设置，请检查设置文件后重试")
	}
	cfg := loaded.config
	cfg.Enabled = *loaded.Enabled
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
	err := s.settings.SaveRemote(next)
	if err == nil {
		s.cfg = next
	}
	return err
}

func (s *Service) State() State {
	s.updates.refreshTrial()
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
	defer s.controlsChanged()
	// Keep the same lock order as the receiver's grant check. A retry
	// must also re-pin sync files if the original settings load failed.
	s.receiver.mu.Lock()
	defer s.receiver.mu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failure != nil {
		s.invalidate()
		s.cfg = config{}
		s.identity = nil
		s.failure = s.load()
		s.updates.setProxy(s.cfg.UseViewerProxy)
		s.updates.attach(s.settings)
		s.updates.setTrials(s.cfg.ViewerTrials && s.failure == nil)
		for _, g := range s.cfg.Grants {
			s.authorize(g)
		}
	}
	if s.failure == nil && s.receiver.loadErr != nil && s.options.Books != nil {
		s.receiver.init(s)
	}
	for _, l := range s.links {
		if l.Issue != "" {
			l.stop()
		}
	}
	s.restore()
	s.updates.automatic(s.cfg.Enabled && s.failure == nil, time.Now())
	return s.state(), nil
}

func (s *Service) state() State {
	out := State{Enabled: s.cfg.Enabled, HasPassword: len(s.cfg.Verifier) != 0, Status: "已关闭", ComputerName: s.options.ComputerName, Code: checksum(s.cfg.Root)}
	out.Background, out.LoginStart = s.cfg.Background, s.cfg.LoginStart
	out.ColorTrayIcon = s.cfg.ColorTrayIcon
	if s.cfg.ManualPort {
		out.FixedPort = s.cfg.Port
	}
	out.UseViewerProxy, out.ViewerTrials = s.cfg.UseViewerProxy, s.cfg.ViewerTrials
	out.Networks = s.refresh()
	s.updates.state(&out)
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
	defer s.controlsChanged()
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

func (s *Service) SetViewerProxy(enabled bool) (State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.cfg
	next.UseViewerProxy = enabled
	if err := s.save(next); err != nil {
		return State{}, err
	}
	s.updates.setProxy(enabled)
	return s.state(), nil
}

func (s *Service) SetEnabled(enable bool) (State, error) {
	defer s.controlsChanged()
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
		s.updates.automatic(false, time.Now())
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
	s.updates.automatic(s.cfg.Enabled && s.failure == nil, time.Now())
	return s.state(), nil
}

func (s *Service) ServiceShutdown() error {
	defer s.receiver.shutdown()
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
	s.updates.close()
	if s.options.StopMonitor != nil {
		s.options.StopMonitor()
	}
	return nil
}
