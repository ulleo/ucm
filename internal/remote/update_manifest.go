package remote

import (
	"crypto/ecdsa"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/ulleo/ucm/internal/library"
)

var (
	releasePattern = regexp.MustCompile(`^(0|[1-9][0-9]{0,4})\.(0|[1-9][0-9]{0,4})\.(0|[1-9][0-9]{0,4})(?:-preview\.([1-9][0-9]{0,3}))?$`)
	buildPattern   = regexp.MustCompile(`^([0-9]{8})\.([1-9][0-9]{0,9})$`)
	hashPattern    = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

func validRelease(version string) bool {
	parts := releasePattern.FindStringSubmatch(version)
	if parts == nil || parts[4] == "9999" {
		return false
	}
	for _, part := range parts[1:4] {
		n, _ := strconv.Atoi(part)
		if n > 65535 {
			return false
		}
	}
	return true
}

func (p Package) validVersion() bool {
	return p.validChannelVersion(false)
}

func (p Package) validChannelVersion(trial bool) bool {
	version, build, _ := strings.Cut(p.VersionName, "+")
	if trial {
		var ok bool
		version, ok = strings.CutSuffix(version, "-dev")
		if !ok || p.Preview || p.VersionCode%1000 == 0 {
			return false
		}
	}
	fields := buildPattern.FindStringSubmatch(build)
	if !validRelease(version) || p.Preview != strings.Contains(version, "-preview.") || fields == nil {
		return false
	}
	_, err := time.Parse("20060102", fields[1])
	sequence, parseErr := strconv.Atoi(fields[2])
	return err == nil && parseErr == nil && (trial || sequence <= p.VersionCode) &&
		p.VersionCode >= 1 && p.VersionCode <= 2100000000
}

// Keep in sync with viewerPayload in viewer-package.mjs. All fields except
// the final notes have a constrained alphabet that excludes newlines.
func (m viewerManifest) payload() []byte {
	return fmt.Appendf(nil, "ucm-viewer-v1\n%s\n%s\n%d\n%t\n%d\n%s\n%s\n%s\n%d\n%d\n%d\n%d\n%s",
		m.ApplicationID, m.VersionName, m.VersionCode, m.Preview, m.Size, m.SHA256, m.CertificateSHA256,
		m.SourceSHA256, m.ConnectionMin, m.ConnectionMax, m.ReadingMin, m.ReadingMax, m.Notes)
}

func signedPackage(manifest []byte, pin string, preview bool) *Package {
	return verifiedPackage(manifest, pin, preview, false)
}

func verifiedPackage(manifest []byte, pin string, preview, trial bool) *Package {
	var m viewerManifest
	if len(manifest) > library.MaxViewerManifestSize || json.Unmarshal(manifest, &m) != nil ||
		m.CertificateSHA256 != pin || viewerDigest(m.Certificate) != pin ||
		m.ApplicationID != "com.ulleo.ucm.viewer" || !m.validChannelVersion(trial) || m.Preview && !preview ||
		m.Size < 1 || m.Size > library.MaxViewerAPKSize || !hashPattern.MatchString(m.SHA256) ||
		!hashPattern.MatchString(m.SourceSHA256) || strings.TrimSpace(m.Notes) == "" ||
		m.ConnectionMin < 1 || m.ReadingMin < 1 || !m.compatible() {
		return nil
	}
	// Android bounds the entire update/info JSON response at 64 KiB.
	if wire, err := json.Marshal(m.Package); err != nil || len(wire)+1 > 65536 {
		return nil
	}
	cert, err := x509.ParseCertificate(m.Certificate)
	if err != nil {
		return nil
	}
	var algo x509.SignatureAlgorithm
	switch cert.PublicKey.(type) {
	case *rsa.PublicKey:
		algo = x509.SHA256WithRSA
	case *ecdsa.PublicKey:
		algo = x509.ECDSAWithSHA256
	default:
		return nil
	}
	if cert.CheckSignature(algo, m.payload(), m.Signature) != nil {
		return nil
	}
	return &m.Package
}
