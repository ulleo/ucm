package remote

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/ulleo/ucm/internal/library"
)

// Local verification and GitHub I/O never hold the service or library locks.
// Only export and the two update routes wait for initial disk verification.
type viewerUpdates struct {
	mu       sync.Mutex
	workers  sync.WaitGroup
	ready    chan struct{}
	current  *viewerAPK
	trial    trialSource
	cache    *library.ViewerSettings
	source   releaseSource
	books    *library.Service
	useProxy bool
	last     time.Time
	status   string
	enabled  bool
	closed   bool
	manual   bool
	cancel   context.CancelFunc
}

func (u *viewerUpdates) init(o Options, cache *library.ViewerSettings) {
	m := bundledPackage(o.APK, o.Manifest)
	preview := strings.Contains(o.Version, "-preview.")
	if m == nil || m.Preview && !preview {
		return
	}
	u.current = &viewerAPK{m.Package, o.APK}
	u.books = o.Books
	if !validRelease(o.Version) || !m.validVersion() || !hashPattern.MatchString(m.CertificateSHA256) {
		return
	}
	u.source = releaseSource{
		client: &http.Client{Transport: o.UpdateTransport, CheckRedirect: githubRedirect},
		pin:    m.CertificateSHA256, preview: preview, bundled: viewerDigest(o.Manifest),
	}
	u.attach(cache)
}

// Retry can recover the settings directory after a failed initial load.
func (u *viewerUpdates) attach(cache *library.ViewerSettings) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.cache != nil || cache == nil || u.closed || u.source.pin == "" {
		return
	}
	u.cache = cache
	u.ready = make(chan struct{})
	u.workers.Add(1)
	go u.restore()
}

func (u *viewerUpdates) restore() {
	defer u.workers.Done()
	last, _ := u.cache.LoadViewerCheck()
	best := u.current
	for _, preview := range []bool{false, true} {
		if preview && !u.source.preview {
			break
		}
		apk, manifest, err := u.cache.LoadViewerAPK(preview)
		if err != nil || manifest == nil {
			continue
		}
		p := signedPackage(manifest, u.source.pin, preview)
		if p != nil && p.Preview == preview && p.VersionCode > best.VersionCode && p.matches(apk) {
			best = &viewerAPK{*p, apk}
		}
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	u.current, u.last = best, last
	close(u.ready)
	u.schedule(time.Now())
}

func (u *viewerUpdates) published() *viewerAPK {
	u.mu.Lock()
	if ready := u.ready; ready != nil {
		u.mu.Unlock()
		<-ready
		u.mu.Lock()
	}
	defer u.mu.Unlock()
	return u.current
}

func (u *viewerUpdates) state(out *State) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if selected := u.chosenLocked(); selected != nil {
		p := selected.Package
		out.APK = &p
	}
	out.TrialStatus = u.trial.status
	out.CanCheckUpdate = !u.closed && u.cache != nil
	out.CheckingUpdate, out.UpdateStatus = u.cancel != nil, u.status
}

func (u *viewerUpdates) automatic(enabled bool, now time.Time) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.enabled = enabled
	if !enabled && !u.manual && u.cancel != nil {
		u.cancel()
	}
	u.schedule(now)
}

// The existing network monitor ticks after wake and while running in the tray.
// Remember the attempt even on failure so an offline host doesn't poll in a loop.
func (u *viewerUpdates) schedule(now time.Time) {
	if !u.enabled || u.closed || u.cancel != nil || u.cache == nil {
		return
	}
	select {
	case <-u.ready:
	default:
		return
	}
	if u.last.In(now.Location()).Format(time.DateOnly) != now.Format(time.DateOnly) {
		u.start(false, now)
	}
}

func (s *Service) CheckViewerUpdate() error {
	u := &s.updates
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.closed || u.cache == nil {
		return errors.New("当前版本无法检查 Viewer 更新")
	}
	if u.cancel == nil {
		u.start(true, time.Now())
	}
	return nil
}

func (u *viewerUpdates) start(manual bool, now time.Time) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	useProxy := u.useProxy
	u.cancel, u.manual, u.status = cancel, manual, "正在检查 Viewer 更新…"
	u.workers.Add(1)
	go func() {
		defer u.workers.Done()
		defer cancel()
		current := u.published()
		recordErr := u.cache.SaveViewerCheck(now)
		next, manifest, err := u.download(ctx, current.VersionCode, useProxy)
		proxyFailed := useProxy && err != nil
		if ctx.Err() != nil {
			err = ctx.Err()
		} else if err == nil && next != nil {
			// Once the atomic write succeeds it is authoritative, even if
			// the user disabled automatic checks while it was in progress.
			err = u.cache.SaveViewerAPK(next.Preview, next.data, manifest)
		}
		u.mu.Lock()
		defer u.mu.Unlock()
		u.last, u.cancel = now, nil
		switch {
		case errors.Is(err, context.Canceled):
			u.status = "已停止检查 Viewer 更新"
		case errors.Is(err, errUpdateProxy):
			u.status = "无法检查 Viewer 更新，继续提供原有安装包。请在「ExHentai 网络设置」中保存有效的代理地址，或关闭更新代理后重试。"
		case errors.Is(err, errRateLimited):
			u.status = "GitHub 接口限流，未能从发布订阅确认新版。继续提供原有安装包，请在 " + u.source.apiReset.Format("15:04:05") + " 后重试。"
		case proxyFailed:
			u.status = "通过代理检查或下载失败，继续提供原有安装包。请确认「ExHentai 网络设置」中的代理可访问 GitHub 后重试。"
		case err != nil:
			u.status = "检查或下载失败，继续提供原有安装包。请稍后重试。"
		case next == nil && !u.source.apiReset.IsZero():
			u.status = "GitHub 接口限流，已检查最近发布的版本，未发现兼容新版。"
		case next == nil:
			u.status = "没有可用的兼容新版"
		default:
			u.current = next
			u.status = "已下载并核验 Viewer " + next.VersionName
		}
		if recordErr != nil {
			u.status += "（未能保存检查时间）"
		}
	}()
}

func (u *viewerUpdates) close() {
	u.mu.Lock()
	u.closed = true
	if u.cancel != nil {
		u.cancel()
	}
	u.mu.Unlock()
	u.workers.Wait()
}

func (u *viewerUpdates) available() bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.current != nil
}
