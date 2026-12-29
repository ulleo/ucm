package remote

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"fmt"
	"net"
	"time"
)

type identity struct {
	root *x509.Certificate
	key  *ecdsa.PrivateKey
}

func generateIdentity() (*identity, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	ca := &x509.Certificate{
		Subject:   pkix.Name{CommonName: "ucm Viewer"},
		NotBefore: now.Add(-time.Hour), NotAfter: now.AddDate(20, 0, 0),
		IsCA: true, BasicConstraintsValid: true, MaxPathLenZero: true,
		KeyUsage: x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, ca, ca, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	root, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	return &identity{root, key}, nil
}

var errVault = errors.New("无法访问系统安全存储，请允许访问后重试")

func (id *identity) seal(o Options) ([]byte, error) {
	data, err := x509.MarshalECPrivateKey(id.key)
	if err != nil {
		return nil, err
	}
	if o.Seal == nil {
		return nil, errVault
	}
	defer clear(data)
	return o.Seal(data)
}

func (s *Service) restore() {
	s.problem = ""
	if !s.cfg.Enabled || s.identity != nil {
		return
	}
	s.problem = errVault.Error()
	if s.options.Open == nil {
		return
	}
	root, err := x509.ParseCertificate(s.cfg.Root)
	if err != nil || !root.IsCA || root.CheckSignatureFrom(root) != nil || time.Now().After(root.NotAfter) {
		return
	}
	data, err := s.options.Open(s.cfg.Sealed)
	if err != nil {
		return
	}
	defer clear(data)
	key, err := x509.ParseECPrivateKey(data)
	if err != nil || !key.PublicKey.Equal(root.PublicKey) {
		return
	}
	s.identity = &identity{root, key}
	s.problem = ""
}

func checksum(der []byte) string {
	root, err := x509.ParseCertificate(der)
	if err != nil {
		return ""
	}
	hash := sha256.Sum256(root.RawSubjectPublicKeyInfo)
	return fmt.Sprintf("%X-%X-%X-%X-%X", hash[:2], hash[2:4], hash[4:6], hash[6:8], hash[8:10])
}

func (id *identity) certificate(ip net.IP) (tls.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	now := time.Now()
	leaf := &x509.Certificate{
		Subject:     pkix.Name{CommonName: "ucm Viewer Server"},
		IPAddresses: []net.IP{ip},
		NotBefore:   now.Add(-time.Hour), NotAfter: now.AddDate(0, 3, 0),
		KeyUsage:    x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, leaf, id.root, &key.PublicKey, id.key)
	if err != nil {
		return tls.Certificate{}, err
	}
	return tls.Certificate{Certificate: [][]byte{der, id.root.Raw}, PrivateKey: key}, nil
}
