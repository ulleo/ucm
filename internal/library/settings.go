package library

import (
	"errors"
	"maps"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v4"
)

type profile struct {
	WebPBackup    string   `yaml:"webp_backup,omitempty"`
	ResolvedRoots bool     `yaml:"resolved_download_roots,omitempty"`
	Downloads     []string `yaml:"protected_downloads,omitempty"`
	Sources       []string `yaml:"protected_sources,omitempty"`
	Desktop       bool     `yaml:"desktop"`
	Paths         Paths    `yaml:"paths"`
}

func (s *Service) Settings() Paths {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.current
}

// NetworkSettings is read only when the current library's network panel opens.
// Keep credentials out of path queries and previews of arbitrary legacy YAML.
func (s *Service) NetworkSettings() Network {
	p := s.Settings()
	p.Network.Cookie = networkCookie(p)
	return p.Network
}

// ReopeningWindow lets the next desktop window reuse the active library.
// The UI thread must not wait for a worker or a login restore.
func ReopeningWindow(s *Service) {
	s.reattachWindow.Store(true)
}

func (s *Service) Resume() (*Page, error) {
	s.resumeMu.Lock()
	defer s.resumeMu.Unlock()
	if s.reattachWindow.Swap(false) {
		// Reuse the active library without invalidating open reading sessions.
		s.mu.RLock()
		opened := s.path != ""
		s.mu.RUnlock()
		if opened {
			return s.List(1)
		}
	}
	return s.resume(true)
}

func (s *Service) resume(desktop bool) (*Page, error) {
	if err := s.lockWrite(); err != nil {
		// A reloaded WebView can reattach to this worker without reopening
		// the database, rewriting settings, or resetting task progress.
		if errors.Is(err, errRunning) || errors.Is(err, errBusy) {
			return s.List(1)
		}
		return nil, err
	}
	defer s.unlockWrite()
	if desktop && s.startupErr != nil {
		PrepareDesktop(s)
	}
	create := desktop && s.autoCreate && s.path == ""
	if desktop {
		s.autoCreate = false
	}
	p, err := s.savedPaths()
	if err != nil {
		s.activity.disable()
		return nil, err
	}
	if p.Database == "" {
		if create {
			return s.createInitialWorkspace()
		}
		s.prepareLog(p)
		return nil, nil
	}
	var page *Page
	if _, err = loadWorkspaceSettings(&p); err == nil {
		page, err = s.activate(p, nil, nil)
	}
	if err != nil && s.activity != nil {
		if s.rememberLibrary(p.Database, false) == nil {
			s.prepareLog(p)
		} else {
			s.activity.disable()
		}
	}
	return page, err
}

// Only the first foreground launch may initialize an empty profile. Use the
// same path checks, exclusive creation and activation as a manual new library.
func (s *Service) createInitialWorkspace() (*Page, error) {
	dir := filepath.Dir(s.settingsFile)
	if info, err := os.Lstat(dir); err == nil && !info.IsDir() || err != nil && !os.IsNotExist(err) {
		return nil, errors.New("无法创建默认工作库，请检查桌面设置目录。")
	}
	p := Paths{Database: filepath.Join(dir, "workspace.db"), Network: Network{Delay: 1.5}}
	for _, name := range []string{p.Database, p.Database + ".backup"} {
		if _, err := os.Lstat(name); !os.IsNotExist(err) {
			return nil, errors.New("默认工作库位置已被占用或无法访问。请在设置中打开已有工作库，或选择其他位置新建。")
		}
	}
	if err := s.validatePaths(p); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, errors.New("无法创建默认工作库，请检查桌面设置目录是否可写。")
	}
	if err := createDatabase(p); err != nil {
		return nil, err
	}
	return s.activate(p, &Paths{}, &workspaceWrite{})
}

func (s *Service) readProfile() (profile, error) {
	data, err := os.ReadFile(s.settingsFile)
	if os.IsNotExist(err) {
		return profile{}, nil
	}
	var saved profile
	if err != nil || yaml.Unmarshal(data, &saved) != nil || !saved.Desktop || !filepath.IsAbs(saved.Paths.Database) {
		return profile{}, errors.New("无法读取桌面设置，不能确认历史下载源。请保留当前文件，从手动备份找回原 desktop.yaml，再重试打开。UCM 备份包不包含此文件。")
	}
	return saved, nil
}

// ViewerUpdateProxy reads the atomically published profile even before login
// restore or with a read-only library open. Keep it off the Wails service and
// never resolve the cookie file, touch library paths or wait for a writer.
func ViewerUpdateProxy(s *Service) (*url.URL, error) {
	if s == nil || checkSettingsFile(s.settingsFile) != nil {
		return nil, errors.New("无法读取桌面代理设置。")
	}
	saved, err := s.readProfile()
	if err != nil {
		return nil, err
	}
	return proxyURL(strings.TrimSpace(saved.Paths.Network.Proxy))
}

func (s *Service) savedPaths() (Paths, error) {
	if s.startupErr != nil {
		return Paths{}, s.startupErr
	}
	saved, err := s.readProfile()
	if err != nil || !saved.Desktop {
		return Paths{}, err
	}
	s.restore(saved)
	s.webPBackup = saved.WebPBackup
	// Activation and scans persist all known sources here. The selected
	// database is checked again in checkWorking. Reopening a different
	// catalog must not require recovery of the previous SQLite file.
	return saved.Paths, nil
}

func (s *Service) saveProfile(path string, p Paths) error {
	return s.publishProfile(p, func(data []byte) error { return writeProfile(path, data) })
}

func (s *Service) publishProfile(p Paths, write func([]byte) error) error {
	host := Paths{Database: p.Database, CookieFile: p.CookieFile,
		Network: Network{Cookie: p.Network.Cookie, Proxy: p.Network.Proxy}}
	data, err := yaml.Marshal(profile{
		Desktop: true, Paths: host, WebPBackup: s.webPBackup, Sources: slices.Sorted(maps.Keys(s.sources)),
		ResolvedRoots: len(s.pendingRoots) == 0, Downloads: s.downloads,
	})
	if err != nil {
		return err
	}
	if err := write(data); err != nil {
		return err
	}
	s.savedSources = len(s.sources)
	s.savedDownloads = len(s.downloads)
	if v := s.viewer.Load(); v != nil {
		v.protect(p)
	}
	return nil
}

func writeProfile(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".desktop-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func absolute(value string) (string, error) {
	if strings.TrimSpace(value) == "" {
		return "", nil
	}
	if value == "~" || strings.HasPrefix(filepath.ToSlash(value), "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		value = home + value[1:]
	}
	// Abs and Join collapse "alias/.." before resolving alias. Resolve
	// through the final parent segment first, allowing new leaves after it.
	slash := filepath.ToSlash(value)
	if strings.Contains("/"+slash+"/", "/../") {
		if !filepath.IsAbs(value) {
			if filepath.VolumeName(value) != "" {
				return "", errors.New("请指定完整路径。")
			}
			base, err := os.Getwd()
			if err != nil {
				return "", err
			}
			slash = filepath.ToSlash(base) + "/" + slash
		}
		end := strings.LastIndex(slash+"/", "/../") + 3
		parent, err := filepath.EvalSymlinks(filepath.FromSlash(slash[:end]))
		if err != nil {
			return "", err
		}
		return filepath.Join(parent, filepath.FromSlash(slash[end:])), nil
	}
	return filepath.Abs(value)
}

func (p *Paths) resolve() error {
	cookie, err := absolute(p.CookieFile)
	if err != nil {
		return errors.New("旧版 Cookie 文件路径无效。")
	}
	p.CookieFile = cookie
	for _, v := range []*string{&p.Database, &p.Download, &p.Export, &p.Kavita, &p.Translations} {
		path, err := absolute(*v)
		if err != nil {
			return err
		}
		*v = path
	}
	return nil
}

type Network struct {
	Cookie string  `json:"cookie" yaml:"cookie"`
	Proxy  string  `json:"proxy" yaml:"proxy"`
	Delay  float64 `json:"delay" yaml:"delay,omitempty"`
}

func (s *Service) Preview(config string) (Setup, error) {
	data, err := os.ReadFile(config)
	if err != nil {
		return Setup{}, errors.New("无法读取旧版 YAML 文件。")
	}
	var old struct {
		Paths struct {
			Paths       `yaml:",inline"`
			NewDownload string `yaml:"new_download"`
		} `yaml:"paths"`
		Network struct {
			Cookie string `yaml:"cookie"`
			Proxy  string `yaml:"proxy"`
			Delay  string `yaml:"delay"`
		} `yaml:"exhentai"`
	}
	if yaml.Unmarshal(data, &old) != nil {
		return Setup{}, errors.New("旧版 YAML 格式不正确，请检查路径和网络配置。")
	}
	p := old.Paths.Paths
	p.Network = Network{Cookie: old.Network.Cookie, Proxy: old.Network.Proxy, Delay: 1.5}
	// The old settings form saved edited numbers as strings.
	if raw := strings.TrimSpace(old.Network.Delay); raw != "" {
		delay, err := strconv.ParseFloat(raw, 64)
		if err != nil || delay < 0 || math.IsNaN(delay) || math.IsInf(delay, 0) {
			return Setup{}, errors.New("旧版 YAML 中的请求延迟应为非负数。")
		}
		p.Network.Delay = delay
	}
	if p.Download == "" {
		p.Download = old.Paths.NewDownload
	}
	if p.Download == "" {
		p.Download = "~/Downloads/ehv/new-download/download"
	}
	if p.Translations == "" {
		p.Translations = "~/Downloads/ehv/tag_translations.json"
	}
	if err := p.resolve(); err != nil {
		return Setup{}, err
	}
	req := Setup{Mode: "import", Paths: p, LegacyConfig: config, LegacyDatabase: p.Database}
	req.Paths.Database = ""
	return req, nil
}
