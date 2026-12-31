package remote

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/ulleo/ucm/internal/library"
)

// HostInfo is the public part of one connection. Address is the selected
// route. Both routes share the same verified identity and library.
type HostInfo struct {
	Address        string                `json:"address"`
	PrimaryAddress string                `json:"primaryAddress"`
	BackupAddress  string                `json:"backupAddress"`
	Name           string                `json:"name"`
	Code           string                `json:"code"`
	ID             string                `json:"id"`
	Library        library.ViewerLibrary `json:"library"`
	Issue          string                `json:"issue,omitempty"`
}

type credentialStore struct {
	seal, open func([]byte) ([]byte, error)
	remove     func([]byte)
}

type desktopRecord struct {
	Host   HostInfo `json:"host"`
	Sealed []byte   `json:"sealed,omitempty"`
}

// The root and bearer token must stay together in the protected record.
// Changing any public profile field cannot rebind a token to a different CA.
type desktopLogin struct {
	Root  []byte
	Token string
}

type desktopState struct {
	desktopRecord
	active *desktopConnection
}

// DesktopClient is internal to the shelf service, never a Wails service.
// Changes are serial, while concurrent image reads share an immutable session.
type DesktopClient struct {
	books   *library.Service
	store   credentialStore
	expired func()
	mu      sync.Mutex
	state   atomic.Pointer[desktopState]
	probe   *desktopPeer
}

type desktopPeer struct {
	host HostInfo
	root *x509.Certificate
}

var (
	errDesktopLogin   = errors.New("远程登录已失效，请重新配对")
	errDesktopHost    = errors.New("无法确认电脑身份，请核对地址和校验码后重新配对")
	errDesktopProfile = errors.New("远程连接配置已损坏，请检查后重试")
)

func NewDesktopClient(books *library.Service, expired func()) *DesktopClient {
	c := newDesktopClient(books, desktopCredentialStore())
	c.expired = expired
	return c
}

func newDesktopClient(books *library.Service, store credentialStore) *DesktopClient {
	c := &DesktopClient{books: books, store: store}
	var r desktopRecord
	data, err := library.LoadDesktopClient(books)
	if err == nil && data != nil {
		var saved struct {
			Host   *HostInfo
			Sealed []byte
		}
		if json.Unmarshal(data, &saved) != nil || saved.Host == nil {
			err = errDesktopProfile
		} else {
			r = desktopRecord{Host: *saved.Host, Sealed: saved.Sealed}
			if !r.valid() {
				err = errDesktopProfile
			}
		}
	}
	if err != nil {
		r = desktopRecord{Host: HostInfo{Issue: err.Error()}}
	}
	c.state.Store(&desktopState{desktopRecord: r})
	return c
}

func (r desktopRecord) valid() bool {
	h := r.Host
	if h == (HostInfo{}) {
		return len(r.Sealed) == 0
	}
	primary, err := desktopAddress(h.PrimaryAddress)
	if err != nil || primary != h.PrimaryAddress || h.ID == "" || h.Issue != "" {
		return false
	}
	if h.BackupAddress != "" {
		backup, err := desktopAddress(h.BackupAddress)
		if err != nil || backup != h.BackupAddress || backup == primary {
			return false
		}
	}
	return h.Address != "" && (h.Address == primary || h.Address == h.BackupAddress)
}

func (c *DesktopClient) Saved() HostInfo { return c.state.Load().Host }

func desktopID(root *x509.Certificate) string {
	sum := sha256.Sum256(root.RawSubjectPublicKeyInfo)
	return hex.EncodeToString(sum[:])
}

func (c *DesktopClient) Probe(ctx context.Context, address string) (HostInfo, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.probe = nil
	if issue := c.Saved().Issue; issue != "" {
		return HostInfo{}, errors.New(issue)
	}
	at, err := desktopAddress(address)
	if err != nil {
		return HostInfo{}, err
	}
	peer, err := probeDesktop(ctx, at, c.Saved())
	if err != nil {
		return HostInfo{}, err
	}
	c.probe = peer
	return peer.host, nil
}

func (c *DesktopClient) unlock(state *desktopState) (*x509.Certificate, string, error) {
	if state.active != nil {
		return state.active.root, state.active.token, nil
	}
	if state.Host.Issue != "" {
		return nil, "", errors.New(state.Host.Issue)
	}
	if len(state.Sealed) == 0 {
		return nil, "", errDesktopLogin
	}
	if c.store.open == nil {
		return nil, "", errVault
	}
	data, err := c.store.open(state.Sealed)
	if err != nil {
		return nil, "", errVault
	}
	defer clear(data)
	var login desktopLogin
	if json.Unmarshal(data, &login) != nil || !validDesktopToken(login.Token) {
		return nil, "", errDesktopProfile
	}
	root, err := x509.ParseCertificate(login.Root)
	if err != nil || !root.IsCA || root.CheckSignatureFrom(root) != nil ||
		desktopID(root) != state.Host.ID || checksum(root.Raw) != state.Host.Code {
		return nil, "", errDesktopHost
	}
	return root, login.Token, nil
}

func (c *DesktopClient) remove(sealed []byte) {
	if len(sealed) > 0 && c.store.remove != nil {
		c.store.remove(sealed)
	}
}

// Publish only after persistence. Cancel requests issued on the previous
// route, including responses still in flight during a source switch.
func (c *DesktopClient) commit(next desktopRecord, active *desktopConnection) error {
	prev := c.state.Load()
	record := next
	record.Host.Library = library.ViewerLibrary{} // epochs are valid only for this live session
	previous := prev.Host
	previous.Library = library.ViewerLibrary{}
	if record.Host != previous || !bytes.Equal(record.Sealed, prev.Sealed) {
		if err := library.SaveDesktopClient(c.books, record); err != nil {
			return err
		}
	}
	c.state.Store(&desktopState{desktopRecord: next, active: active})
	c.probe = nil
	if prev.active != nil {
		prev.active.close()
	}
	if !bytes.Equal(prev.Sealed, next.Sealed) {
		c.remove(prev.Sealed)
	}
	return nil
}

func (c *DesktopClient) Pair(ctx context.Context, address, code, password string) (HostInfo, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	at, err := desktopAddress(address)
	if err != nil {
		return HostInfo{}, err
	}
	p := c.probe
	if p == nil || at != p.host.Address || code != p.host.Code {
		return HostInfo{}, errors.New("请先逐组核对电脑上的校验码")
	}
	if strings.TrimSpace(password) == "" || len(password) > 256 {
		return HostInfo{}, errors.New("请输入访问密码，最多 256 个 UTF-8 字节")
	}
	if c.store.seal == nil {
		return HostInfo{}, errVault
	}
	prev := c.state.Load()
	host := p.host
	var oldToken string
	if prev.Host.ID == host.ID {
		if root, token, err := c.unlock(prev); err == nil && root.Equal(p.root) {
			oldToken = token
		}
	}
	conn := newDesktopConnection(host, p.root, "")
	var sealed []byte
	defer func() {
		if c.state.Load().active != conn {
			c.remove(sealed)
			if conn.token != "" && conn.token != oldToken {
				conn.discard(conn.token)
			}
			conn.close()
		}
	}()
	name, _ := os.Hostname()
	name, _, _ = strings.Cut(name, ".")
	if strings.TrimSpace(name) == "" || len(name) > 256 {
		name = "UCM 桌面端"
	}
	if err := conn.login(ctx, name, password); err != nil {
		return HostInfo{}, err
	}
	if err := conn.session(ctx); err != nil {
		return HostInfo{}, err
	}
	secret, err := json.Marshal(desktopLogin{Root: conn.root.Raw, Token: conn.token})
	if err != nil {
		return HostInfo{}, errVault
	}
	sealed, err = c.store.seal(secret)
	clear(secret)
	if err != nil || len(sealed) == 0 {
		return HostInfo{}, errVault
	}
	if err := ctx.Err(); err != nil {
		return HostInfo{}, err
	}
	if err := c.commit(desktopRecord{Host: conn.host, Sealed: sealed}, conn); err != nil {
		return HostInfo{}, err
	}
	if oldToken != "" && oldToken != conn.token {
		conn.discard(oldToken)
	}
	return conn.host, nil
}

func (c *DesktopClient) Reconnect(ctx context.Context) (HostInfo, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.connect(ctx, c.Saved())
}

// Never fall back to another route on failure. In particular a forwarded
// address may use a metered connection and still requires the original IP.
func (c *DesktopClient) SwitchAddress(ctx context.Context, address string, backup bool) (HostInfo, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	at, err := desktopAddress(address)
	if err != nil {
		return HostInfo{}, err
	}
	h := c.Saved()
	if backup {
		if at == h.PrimaryAddress {
			return HostInfo{}, errors.New("备用地址和端口与原地址相同")
		}
		h.BackupAddress = at
	} else {
		h.PrimaryAddress = at
		if at == h.BackupAddress {
			h.BackupAddress = ""
		}
	}
	h.Address = at
	return c.connect(ctx, h)
}

func (c *DesktopClient) connect(ctx context.Context, host HostInfo) (HostInfo, error) {
	prev := c.state.Load()
	root, token, err := c.unlock(prev)
	if err != nil {
		return HostInfo{}, err
	}
	conn := newDesktopConnection(host, root, token)
	err = conn.session(ctx)
	if err == nil {
		err = ctx.Err()
	}
	if err == nil {
		err = c.commit(desktopRecord{Host: conn.host, Sealed: prev.Sealed}, conn)
	}
	if err != nil {
		conn.close()
		if errors.Is(err, errDesktopLogin) {
			c.expire(prev)
		}
		return HostInfo{}, err
	}
	return conn.host, nil
}

func (c *DesktopClient) expire(prev *desktopState) {
	h := prev.Host
	h.Library = library.ViewerLibrary{}
	if err := c.commit(desktopRecord{Host: h}, nil); err != nil {
		if prev.active != nil {
			prev.active.close()
		}
		h.Issue = err.Error()
		c.state.Store(&desktopState{desktopRecord: desktopRecord{Host: h}})
		c.remove(prev.Sealed)
	}
	// Only a rejected saved session reaches here. A failed login attempt
	// or an offline host must leave the current shelf intact.
	if c.expired != nil {
		c.expired()
	}
}

// Forget is local and works offline, just like deleting a phone connection.
func (c *DesktopClient) Forget(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if issue := c.Saved().Issue; issue != "" {
		return errors.New(issue)
	}
	return c.commit(desktopRecord{}, nil)
}

func (c *DesktopClient) PostFor(ctx context.Context, hostID, path string, body []byte) (int, http.Header, []byte, error) {
	switch path {
	case "/v1/catalog", "/v1/detail", "/v1/tags", "/v1/cover", "/v1/open", "/v1/page", "/v1/check", "/v1/close":
	default:
		return 0, nil, nil, errors.New("不支持的远程阅读请求")
	}
	state := c.state.Load()
	conn := state.active
	if conn == nil {
		return 0, nil, nil, errors.New("请先连接远程书库")
	}
	if state.Host.ID != hostID {
		return 0, nil, nil, errors.New("连接已切换，请重新打开书架")
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(conn.ctx, cancel)
	defer stop()
	status, header, data, err := conn.post(ctx, path, body, conn.token)
	if state != c.state.Load() {
		return 0, nil, nil, errors.New("连接已切换，请重新打开书架")
	}
	if status == http.StatusUnauthorized {
		c.mu.Lock()
		if state == c.state.Load() {
			c.expire(state)
		}
		c.mu.Unlock()
	}
	return status, header, data, err
}
