package remote

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/ulleo/ucm/internal/library"
	"github.com/ulleo/ucm/internal/pagecodec"
)

var (
	errDesktopOffline = errors.New("无法连接电脑，请检查地址、网络和 UCM 远程阅读服务")
	errDesktopReply   = errors.New("无法识别电脑返回的资料")
)

func desktopAddress(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(strings.ToLower(raw), "https://") {
		raw = strings.TrimSuffix(raw[len("https://"):], "/")
	}
	at, err := netip.ParseAddrPort(raw)
	if err != nil || !at.Addr().Is4() || at.Port() == 0 || (!at.Addr().IsGlobalUnicast() && !at.Addr().IsLoopback()) {
		return "", errors.New("请填写电脑的 IPv4 地址和端口")
	}
	return at.String(), nil
}

func desktopNetworkError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var cert *tls.CertificateVerificationError
	if errors.Is(err, errDesktopHost) || errors.As(err, &cert) {
		return errDesktopHost
	}
	return errDesktopOffline
}

// Probe sends no HTTP data. The first TLS handshake has no trusted CA yet,
// so explicitly verify the advertised two-certificate chain and target IP.
// All subsequent requests use normal TLS verification with that CA alone.
func probeDesktop(ctx context.Context, address string, saved HostInfo) (*desktopPeer, error) {
	var peer desktopPeer
	config := &tls.Config{
		MinVersion: tls.VersionTLS12, InsecureSkipVerify: true,
		VerifyConnection: func(cs tls.ConnectionState) error {
			chain := cs.PeerCertificates
			if len(chain) != 2 {
				return errDesktopHost
			}
			root := chain[1]
			if !root.IsCA || !bytes.Equal(root.RawSubject, root.RawIssuer) || root.CheckSignatureFrom(root) != nil {
				return errDesktopHost
			}
			roots := x509.NewCertPool()
			roots.AddCert(root)
			host := HostInfo{Address: address, PrimaryAddress: address, Code: checksum(root.Raw), ID: desktopID(root)}
			if host.ID == saved.ID {
				host.BackupAddress = saved.BackupAddress
				// A saved forwarding route changes the dial address only.
				if address == saved.BackupAddress {
					host.PrimaryAddress = saved.PrimaryAddress
				}
			}
			ip, _, _ := net.SplitHostPort(host.PrimaryAddress)
			if _, err := chain[0].Verify(x509.VerifyOptions{DNSName: ip, Roots: roots}); err != nil {
				return errDesktopHost
			}
			peer = desktopPeer{host, root}
			return nil
		},
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	conn, err := (&tls.Dialer{Config: config}).DialContext(ctx, "tcp4", address)
	if err != nil {
		return nil, desktopNetworkError(ctx, err)
	}
	conn.Close()
	return &peer, nil
}

type desktopConnection struct {
	host   HostInfo
	root   *x509.Certificate
	token  string
	client *http.Client
	ctx    context.Context
	cancel context.CancelFunc
}

func newDesktopConnection(host HostInfo, root *x509.Certificate, token string) *desktopConnection {
	ip, _, _ := net.SplitHostPort(host.PrimaryAddress)
	roots := x509.NewCertPool()
	roots.AddCert(root)
	client := &http.Client{
		Transport: &http.Transport{
			TLSClientConfig:     &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots, ServerName: ip},
			DialContext:         (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
			TLSHandshakeTimeout: 5 * time.Second,
			IdleConnTimeout:     30 * time.Second,
			MaxIdleConnsPerHost: 6,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Timeout:       30 * time.Second,
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &desktopConnection{host, root, token, client, ctx, cancel}
}

func (conn *desktopConnection) close() {
	conn.cancel()
	conn.client.CloseIdleConnections()
}

func desktopResponseLimit(path string, status int) int64 {
	if status != http.StatusOK {
		return 16 << 10
	}
	switch path {
	case "/v1/hello", "/v1/login", "/v1/session", "/v1/logout":
		return 64 << 10
	case "/v1/cover":
		return 4 << 20
	case "/v1/page":
		return int64(pagecodec.MaxBytes)
	}
	return 16 << 20
}

func (conn *desktopConnection) post(ctx context.Context, path string, body []byte, token string) (int, http.Header, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+conn.host.Address+path, bytes.NewReader(body))
	if err != nil {
		return 0, nil, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if err := ctx.Err(); err != nil {
		return 0, nil, nil, err
	}
	if err := conn.ctx.Err(); err != nil {
		return 0, nil, nil, err
	}
	res, err := conn.client.Do(req)
	if err != nil {
		return 0, nil, nil, desktopNetworkError(ctx, err)
	}
	defer res.Body.Close()
	limit := desktopResponseLimit(path, res.StatusCode)
	if res.ContentLength > limit {
		return 0, nil, nil, errDesktopReply
	}
	var data []byte
	if res.ContentLength >= 0 {
		data = make([]byte, res.ContentLength)
		_, err = io.ReadFull(res.Body, data)
	} else {
		data, err = io.ReadAll(io.LimitReader(res.Body, limit+1))
	}
	if err != nil {
		return 0, nil, nil, desktopNetworkError(ctx, err)
	}
	if int64(len(data)) > limit {
		return 0, nil, nil, errDesktopReply
	}
	return res.StatusCode, res.Header, data, nil
}

func (conn *desktopConnection) exchange(ctx context.Context, path string, request, out any) error {
	payload, err := json.Marshal(request)
	if err != nil {
		return err
	}
	defer clear(payload)
	status, _, data, err := conn.post(ctx, path, payload, conn.token)
	if err != nil {
		return err
	}
	defer clear(data)
	if status != http.StatusOK {
		var failure struct{ Code, Message string }
		if json.Unmarshal(data, &failure) != nil || failure.Message == "" {
			return errDesktopReply
		}
		if failure.Code == "unauthorized" {
			return errDesktopLogin
		}
		return errors.New(failure.Message)
	}
	if json.Unmarshal(data, out) != nil {
		return errDesktopReply
	}
	return nil
}

func desktopOffer() ranges {
	v := 1
	return ranges{&v, &v, &v, &v}
}

func validDesktopToken(token string) bool {
	return token != "" && len(token) <= 256 && !strings.ContainsFunc(token, func(r rune) bool { return r < 33 || r > 126 })
}

func (conn *desktopConnection) negotiate(ctx context.Context, path string) error {
	var result struct {
		Connection, Reading         int
		Compatibility, ComputerName string
		Library                     *library.ViewerLibrary
	}
	if err := conn.exchange(ctx, path, desktopOffer(), &result); err != nil {
		return err
	}
	if result.Connection != 1 || result.Reading != 1 || result.Compatibility != "ok" {
		return errors.New("远程阅读协议不兼容，请更新两台电脑的 UCM")
	}
	if path == "/v1/session" {
		if result.Library == nil || len(result.ComputerName) > 256 {
			return errDesktopReply
		}
		conn.host.Name, conn.host.Library = result.ComputerName, *result.Library
	}
	return nil
}

func (conn *desktopConnection) login(ctx context.Context, name, password string) error {
	if err := conn.negotiate(ctx, "/v1/hello"); err != nil {
		return err
	}
	var result struct{ Token string }
	if err := conn.exchange(ctx, "/v1/login", login{desktopOffer(), password, name}, &result); err != nil {
		return err
	}
	if !validDesktopToken(result.Token) {
		return errDesktopReply
	}
	conn.token = result.Token
	return nil
}

func (conn *desktopConnection) session(ctx context.Context) error {
	return conn.negotiate(ctx, "/v1/session")
}

// A failed save must not leak a grant. Revocation of an earlier login is
// likewise best-effort and only attempted against the same verified root.
func (conn *desktopConnection) discard(token string) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, _, _, _ = conn.post(ctx, "/v1/logout", []byte("{}"), token)
}
