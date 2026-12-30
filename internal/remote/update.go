package remote

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"

	"github.com/ulleo/ucm/internal/library"
)

// Package is also the existing Android wire format. The signing certificate
// and the desktop's cache metadata never travel over the LAN.
type Package struct {
	ApplicationID string `json:"applicationId"`
	VersionName   string `json:"versionName"`
	VersionCode   int    `json:"versionCode"`
	Preview       bool   `json:"preview"`
	Notes         string `json:"notes"`
	Size          int    `json:"size"`
	SHA256        string `json:"sha256"`
	ConnectionMin int    `json:"connectionMin"`
	ConnectionMax int    `json:"connectionMax"`
	ReadingMin    int    `json:"readingMin"`
	ReadingMax    int    `json:"readingMax"`
}

type viewerManifest struct {
	Package
	CertificateSHA256 string `json:"certificateSha256"`
	SourceSHA256      string `json:"sourceSha256"`
	Certificate       []byte `json:"certificate"`
	Signature         []byte `json:"signature"`
}

// Publish metadata and immutable bytes together, including across long downloads.
type viewerAPK struct {
	Package
	data []byte
}

func viewerDigest(data []byte) string {
	hash := sha256.Sum256(data)
	return hex.EncodeToString(hash[:])
}

func (p Package) compatible() bool {
	return negotiate(&p.ConnectionMin, &p.ConnectionMax) == "ok" && negotiate(&p.ReadingMin, &p.ReadingMax) == "ok"
}

func (p Package) matches(data []byte) bool {
	return p.Size > 0 && p.Size <= library.MaxViewerAPKSize && p.Size == len(data) && p.SHA256 == viewerDigest(data)
}

// The desktop build checks the embedded APK with apksigner and aapt2. This
// also supports the original, unsigned JSON accompanying an already signed APK.
func bundledPackage(data, manifest []byte) *viewerManifest {
	var m viewerManifest
	if json.Unmarshal(manifest, &m) != nil || m.ApplicationID != "com.ulleo.ucm.viewer" || m.VersionName == "" ||
		m.VersionCode < 1 || !m.compatible() || !m.matches(data) {
		return nil
	}
	return &m
}

// Legacy bundled manifests may have an arbitrary version name. Leave room
// for the prefix and extension within a 255-byte filename.
var apkFilenameVersion = regexp.MustCompile(`^[A-Za-z0-9._+-]{1,240}$`)

func (p Package) exportFilename() string {
	version := p.VersionName
	if !apkFilenameVersion.MatchString(version) {
		version = strconv.Itoa(p.VersionCode)
	}
	return "ucm-viewer-" + version + ".apk"
}

func (s *Service) ExportAPK() (string, error) {
	s.mu.Lock()
	v := s.viewer
	s.mu.Unlock()
	apk := s.updates.selected()
	if s.options.PickAPK == nil || v == nil || apk == nil {
		return "", errors.New("没有可用的 Viewer 安装包，请检查桌面版本")
	}
	path, err := s.options.PickAPK(apk.exportFilename())
	if err != nil || path == "" {
		return "", err
	}
	if err := v.ExportAPK(path, apk.data); err != nil {
		return "", err
	}
	return path, nil
}

func (s *Service) update(w http.ResponseWriter, r *http.Request) {
	apk := s.updates.selected()
	if apk == nil {
		fail(w, 404, "unavailable", "没有可用的 Viewer 安装包")
		return
	}
	if r.URL.Path == "/v1/update/info" {
		reply(w, 200, apk.Package)
		return
	}
	var in struct {
		VersionCode int `json:"versionCode"`
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if decoder.Decode(&in) != nil || decoder.Decode(new(any)) != io.EOF {
		fail(w, 400, "invalid", "无效请求")
		return
	}
	if in.VersionCode != apk.VersionCode {
		fail(w, 409, "changed", "请重新检查更新")
		return
	}
	w.Header().Set("Content-Type", "application/vnd.android.package-archive")
	w.Header().Set("Content-Length", strconv.Itoa(apk.Size))
	w.Write(apk.data)
}
