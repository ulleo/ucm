package remote

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"net/http"
	"slices"
	"strings"
	"time"
)

type Device struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"createdAt"`
}

type grant struct {
	Device Device
	Digest string
}

type access struct {
	id            string
	ctx           context.Context
	cancel        context.CancelFunc
	compatibility string
}

func digest(token string) string {
	sum := sha256.Sum256([]byte(token))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func (s *Service) authorize(g grant) {
	ctx, cancel := context.WithCancel(context.Background())
	s.access[g.Digest] = &access{id: g.Device.ID, ctx: ctx, cancel: cancel}
}

func (s *Service) invalidate() {
	for _, a := range s.access {
		a.cancel()
	}
	clear(s.access)
}

func (s *Service) revoke(id string) error {
	for i, g := range s.cfg.Grants {
		if g.Device.ID != id {
			continue
		}
		next := s.cfg
		next.Grants = slices.Delete(slices.Clone(s.cfg.Grants), i, i+1)
		if err := s.save(next); err != nil {
			return err
		}
		s.access[g.Digest].cancel()
		delete(s.access, g.Digest)
		break
	}
	return nil
}

func (s *Service) RemoveDevice(id string) (State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.revoke(id); err != nil {
		return State{}, err
	}
	return s.state(), nil
}

type login struct {
	ranges
	Password   string `json:"password"`
	DeviceName string `json:"deviceName"`
}

// A single password guards the desktop. Bound verification work across
// addresses, without tying revocation to the slow password calculation.
func (s *Service) login(w http.ResponseWriter, r *http.Request, in login, compatibility string) {
	name := strings.TrimSpace(in.DeviceName)
	if name == "" || len(name) > 256 || len(in.Password) > 256 {
		fail(w, 400, "invalid", "请检查设备名和密码")
		return
	}
	if !s.loginMu.TryLock() {
		fail(w, 429, "throttled", "登录频繁，请稍后重试")
		return
	}
	defer s.loginMu.Unlock()
	s.mu.Lock()
	salt, verifier, retry := s.cfg.Salt, s.cfg.Verifier, s.retryAt
	s.mu.Unlock()
	if time.Now().Before(retry) {
		fail(w, 429, "throttled", "尝试次数过多，请稍后重试")
		return
	}
	hash := verify(in.Password, salt)
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.Context().Err() != nil || !s.cfg.Enabled || s.closed {
		return
	}
	if !bytes.Equal(s.cfg.Salt, salt) || subtle.ConstantTimeCompare(hash, verifier) != 1 {
		s.failures++
		if s.failures >= 5 {
			s.retryAt = time.Now().Add(30 * time.Second)
			s.failures = 0
		}
		fail(w, 401, "password", "访问密码不正确")
		return
	}
	s.failures = 0
	data := make([]byte, 32)
	rand.Read(data)
	token := base64.RawURLEncoding.EncodeToString(data)
	g := grant{Device: Device{ID: rand.Text(), Name: name, CreatedAt: time.Now().UTC()}, Digest: digest(token)}
	next := s.cfg
	next.Grants = append(next.Grants, g)
	if err := s.save(next); err != nil {
		fail(w, 503, "retry", "无法保存授权，请在电脑上检查设置")
		return
	}
	s.authorize(g)
	s.access[g.Digest].compatibility = compatibility
	reply(w, 200, map[string]string{"token": token})
}

func (s *Service) authenticate(r *http.Request) *access {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || token == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || !s.cfg.Enabled {
		return nil
	}
	return s.access[digest(token)]
}
