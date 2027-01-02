package remote

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"net"
	"net/http"
	"strconv"
	"time"
)

// Fingerprint must identify the attached network independently from the
// interface and address. Leave it empty for a temporary grant only.
type Interface struct {
	Name, IP, Fingerprint string
	Index                 int
	Revision              uint64
}

type Network struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	IP           string `json:"ip"`
	Rememberable bool   `json:"rememberable"`
	Mode         string `json:"mode"`
	Address      string `json:"address"`
	Issue        string `json:"issue"`
}

type link struct {
	Network
	key      string
	server   *http.Server
	cancel   context.CancelFunc
	withdraw func()
	renew    time.Time
}

func (l *link) stop() {
	if l.server != nil {
		l.cancel()
		l.server.Close()
		l.server = nil
	}
	if l.withdraw != nil {
		l.withdraw()
		l.withdraw = nil
	}
	l.Address = ""
	l.Issue = ""
}

func (s *Service) stop() {
	for _, l := range s.links {
		l.stop()
	}
}

func (s *Service) monitor() {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-s.quit:
			return
		case <-ticker.C:
			s.mu.Lock()
			if s.cfg.Enabled || len(s.links) > 0 {
				s.refresh()
				s.updates.automatic(s.cfg.Enabled && s.failure == nil, time.Now())
			}
			s.mu.Unlock()
			s.receiver.tick()
		}
	}
}

func (s *Service) refresh() []Network {
	out := []Network{}
	if s.closed || s.options.Interfaces == nil {
		return out
	}
	attached := s.options.Interfaces()
	// Withdraw old addresses before attempting any new listeners.
	live := make(map[Interface]*link, len(attached))
	for _, nic := range attached {
		if net.ParseIP(nic.IP) == nil {
			continue
		}
		l := s.links[nic]
		if l == nil {
			key := sha256.Sum256([]byte(nic.Name + "\x00" + nic.Fingerprint))
			l = &link{key: hex.EncodeToString(key[:]), Network: Network{ID: rand.Text(), Name: nic.Name, IP: nic.IP, Mode: "deny", Rememberable: nic.Fingerprint != ""}}
			if l.Rememberable && s.cfg.Networks[l.key] {
				l.Mode = "remember"
			}
		}
		live[nic] = l
	}
	for nic, l := range s.links {
		if live[nic] == nil {
			l.stop()
		}
	}
	s.links = live
	for _, nic := range attached {
		l := live[nic]
		if l == nil {
			continue
		}
		if l.server != nil && time.Now().After(l.renew) {
			l.stop()
		}
		if !s.canListen(l) {
			l.stop()
		} else if l.server == nil {
			if err := s.listen(l, nic); err != nil {
				l.Issue = err.Error()
			}
		}
		out = append(out, l.Network)
	}
	return out
}

func (s *Service) canListen(l *link) bool {
	return !s.closed && s.cfg.Enabled && s.identity != nil && s.failure == nil && l.Mode != "deny"
}

// SetPort selects one port for all approved addresses. Zero restores automatic
// allocation, keeping the current port as a preference while it remains free.
func (s *Service) SetPort(port int) (State, error) {
	if port < 0 || port > 65535 {
		return State{}, errors.New("请输入 1 至 65535 之间的端口号")
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	// Reserve all replacements before saving or withdrawing a working address.
	pending := make(map[Interface]net.Listener)
	defer func() {
		for _, ln := range pending {
			ln.Close()
		}
	}()
	if port != 0 {
		s.refresh()
		for nic, l := range s.links {
			if !s.canListen(l) || l.Address == net.JoinHostPort(l.IP, strconv.Itoa(port)) {
				continue
			}
			ln, err := s.bind(l.IP, port, true)
			if err != nil {
				return State{}, err
			}
			pending[nic] = ln
		}
	}
	next := s.cfg
	next.ManualPort = port != 0
	if next.ManualPort {
		next.Port = port
	}
	if err := s.save(next); err != nil {
		return State{}, err
	}
	for nic, ln := range pending {
		l := s.links[nic]
		l.stop()
		s.serve(l, nic, ln)
		delete(pending, nic)
	}
	return s.state(), nil
}

func (s *Service) bind(ip string, port int, manual bool) (net.Listener, error) {
	ln, err := net.Listen("tcp", net.JoinHostPort(ip, strconv.Itoa(port)))
	if err != nil && manual {
		return nil, fmt.Errorf("无法监听 %s 的端口 %d，请检查端口占用和权限，或更换端口", ip, port)
	}
	if err != nil && port != 0 {
		ln, err = net.Listen("tcp", net.JoinHostPort(ip, "0"))
	}
	if err != nil {
		return nil, errors.New("无法监听，请检查网络和防火墙后重试")
	}
	cert, err := s.identity.certificate(net.ParseIP(ip))
	if err != nil {
		ln.Close()
		return nil, errors.New("无法生成远程阅读证书，请重试")
	}
	return tls.NewListener(ln, &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{cert}}), nil
}

func (s *Service) listen(l *link, nic Interface) error {
	ln, err := s.bind(l.IP, s.cfg.Port, s.cfg.ManualPort)
	if err != nil {
		return err
	}
	port := ln.Addr().(*net.TCPAddr).Port
	if port != s.cfg.Port {
		next := s.cfg
		next.Port = port
		if err := s.save(next); err != nil {
			ln.Close()
			return errors.New("无法保存服务端口，请检查远程阅读设置后重试")
		}
	}
	s.serve(l, nic, ln)
	return nil
}

func (s *Service) serve(l *link, nic Interface, ln net.Listener) {
	ctx, cancel := context.WithCancel(context.Background())
	server := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// A request after wake-up may beat the next polling tick.
			s.mu.Lock()
			s.refresh()
			s.mu.Unlock()
			if r.Context().Err() != nil {
				panic(http.ErrAbortHandler)
			}
			s.handle(w, r)
		}),
		BaseContext:       func(net.Listener) context.Context { return ctx },
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 12 * time.Second, WriteTimeout: 90 * time.Second, IdleTimeout: time.Minute,
		MaxHeaderBytes: 8192, ErrorLog: log.New(io.Discard, "", 0),
	}
	l.cancel, l.server, l.Address, l.Issue = cancel, server, ln.Addr().String(), ""
	l.renew = time.Now().AddDate(0, 2, 0)
	if s.options.Publish != nil {
		var err error
		l.withdraw, err = s.options.Publish(nic, s.options.ComputerName, ln.Addr().(*net.TCPAddr).Port)
		if err != nil {
			l.Issue = "无法发布自动发现，请手填地址或重试"
		}
	}
	go func() {
		if err := server.Serve(ln); err != nil {
			s.mu.Lock()
			defer s.mu.Unlock()
			if l.server == server {
				l.stop()
				l.Issue = "监听已中断，请重试"
			}
		}
	}()
}

func (s *Service) AllowNetwork(id, mode string) (State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refresh()
	for _, l := range s.links {
		if l.ID != id {
			continue
		}
		if mode != "deny" && mode != "once" && !(mode == "remember" && l.Rememberable) {
			return State{}, errors.New("该网络仅支持本次允许")
		}
		next := s.cfg
		next.Networks = maps.Clone(next.Networks)
		if next.Networks == nil {
			next.Networks = make(map[string]bool)
		}
		delete(next.Networks, l.key)
		if mode == "remember" {
			next.Networks[l.key] = true
		}
		if mode == "deny" {
			l.stop()
		}
		if err := s.save(next); err != nil {
			if mode == "deny" {
				l.Mode = mode
			}
			return State{}, err
		}
		for _, same := range s.links {
			if same == l || l.Rememberable && same.key == l.key {
				same.Mode = mode
				if mode == "once" && same != l {
					same.Mode = "deny"
				}
			}
		}
		return s.state(), nil
	}
	return State{}, errors.New("网络已变化，请重试")
}
