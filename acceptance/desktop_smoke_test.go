package acceptance_test

import (
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ulleo/ucm/internal/library"
	"github.com/ulleo/ucm/internal/remote"
)

func TestDesktopSmoke(t *testing.T) {
	if os.Getenv("EHV_TEST_LAUNCH") != "1" {
		t.Skip("需要已打包的桌面应用")
	}
	t.Run("app", checkDesktopStartup)
	t.Run("viewer", checkViewerPort)
}

func checkDesktopStartup(t *testing.T) {
	home, config := isolatedHome(t)
	// An empty workspace lets the WebView report readiness through Resume.
	s := library.NewDesktop(nil, filepath.Join(config, "ucm", "desktop.yaml"))
	_, err := s.Configure(library.Setup{Mode: "create", Paths: library.Paths{Database: filepath.Join(home, "smoke.db")}})
	shutdown(t, s)
	check(t, err)
	prepareWebView(t, home)
	launchDesktop(t, home, 1)
	checkLaunches(t, home, 1)
}

// The packaged app keeps remote reading off by default. Exercise the same
// service in the test process, isolated from OS networks and key storage.
func checkViewerPort(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	s := remote.New(remote.Options{
		StateDir: dir,
		Interfaces: func() []remote.Interface {
			return []remote.Interface{{Name: "loopback", IP: "127.0.0.1"}}
		},
		// The temporary identity is never reopened. Persist no private key.
		Seal: func([]byte) ([]byte, error) { return []byte("temporary"), nil },
	})
	defer s.ServiceShutdown()
	_, err := s.SetPassword(rand.Text())
	check(t, err)
	state, err := s.SetEnabled(true)
	check(t, err)
	if len(state.Networks) != 1 {
		t.Fatal("缺少测试回环网卡")
	}
	state, err = s.AllowNetwork(state.Networks[0].ID, "once")
	check(t, err)
	if !state.Running || len(state.Networks) != 1 || !strings.HasPrefix(state.Networks[0].Address, "127.0.0.1:") {
		t.Fatal("Viewer 未在本机临时端口启动")
	}

	var cfg struct{ Root []byte }
	check(t, json.Unmarshal(read(t, filepath.Join(dir, "remote.json")), &cfg))
	root, err := x509.ParseCertificate(cfg.Root)
	check(t, err)
	roots := x509.NewCertPool()
	roots.AddCert(root)
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: roots},
	}}
	defer client.CloseIdleConnections()
	const protocols = `{"connectionMin":1,"connectionMax":1,"readingMin":1,"readingMax":1}`
	res, err := client.Post("https://"+state.Networks[0].Address+"/v1/hello", "application/json", strings.NewReader(protocols))
	check(t, err)
	defer res.Body.Close()
	var hello struct{ Compatibility string }
	check(t, json.NewDecoder(res.Body).Decode(&hello))
	if res.StatusCode != http.StatusOK || hello.Compatibility != "ok" {
		t.Fatalf("Viewer 握手失败，HTTP %d，兼容状态 %q", res.StatusCode, hello.Compatibility)
	}
}
