package remote

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
)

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

// APK signature and version are checked at packaging time and again on
// Android. Here we bind both export routes to the same embedded bytes.
func verifyPackage(data, manifest []byte) *Package {
	var p Package
	if len(data) == 0 || json.Unmarshal(manifest, &p) != nil || p.ApplicationID != "com.ulleo.ucm.viewer" || p.VersionName == "" || p.VersionCode < 1 || p.Size != len(data) ||
		negotiate(&p.ConnectionMin, &p.ConnectionMax) != "ok" || negotiate(&p.ReadingMin, &p.ReadingMax) != "ok" {
		return nil
	}
	hash := sha256.Sum256(data)
	if p.SHA256 != hex.EncodeToString(hash[:]) {
		return nil
	}
	return &p
}

func (s *Service) ExportAPK() (string, error) {
	s.mu.Lock()
	v := s.viewer
	s.mu.Unlock()
	if s.apk == nil || s.options.PickAPK == nil || v == nil {
		return "", errors.New("没有可用的 Viewer 安装包，请检查桌面版本")
	}
	path, err := s.options.PickAPK()
	if err != nil || path == "" {
		return "", err
	}
	if err := v.ExportAPK(path, s.options.APK); err != nil {
		return "", err
	}
	return path, nil
}

func (s *Service) update(w http.ResponseWriter, r *http.Request) {
	if s.apk == nil {
		fail(w, 404, "unavailable", "没有可用的 Viewer 安装包")
		return
	}
	if r.URL.Path == "/v1/update/info" {
		reply(w, 200, s.apk)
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
	if in.VersionCode != s.apk.VersionCode {
		fail(w, 409, "changed", "请重新检查更新")
		return
	}
	w.Header().Set("Content-Type", "application/vnd.android.package-archive")
	w.Header().Set("Content-Length", strconv.Itoa(s.apk.Size))
	w.Write(s.options.APK)
}
