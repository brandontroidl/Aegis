// Copyright (c) Cathexis Development (Aegis)
// SPDX-License-Identifier: GPL-2.0-only
//
// modules/mod_proxyscan.go — Open proxy detection on connect.

package modules

import (
	"fmt"
	"log"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/brandontroidl/aegis/config"
	"github.com/brandontroidl/noesis/ircv3"
	"github.com/brandontroidl/noesis/server"
)

type ProxyScan struct {
	storedCfg config.ProxyScanConfig
	enabled       bool
	scanSOCKS4    bool
	scanSOCKS5    bool
	scanHTTP      bool
	socks4Ports   []int
	socks5Ports   []int
	httpPorts     []int
	targetHost    string
	targetPort    int
	timeout       time.Duration
	maxConcurrent int
	glineDuration int
	glineReason   string
	alertChannel  string
	sem           chan struct{}
	totalScans    int64
	totalDetects  int64
	cacheMu       sync.RWMutex
	cache         map[string]time.Time
	moo           *Moo
}

func NewProxyScan(cfg config.ProxyScanConfig) *ProxyScan { return &ProxyScan{storedCfg: cfg, cache: make(map[string]time.Time)} }
func (p *ProxyScan) Name() string { return "mod_proxyscan" }
func (p *ProxyScan) SetMoo(m *Moo) { p.moo = m }

func (p *ProxyScan) Init(s *server.Server) error {
	cfg := p.storedCfg
	if !cfg.Enabled { log.Printf("[%s] disabled", p.Name()); return nil }
	p.enabled = true
	p.scanSOCKS4 = cfg.ScanSOCKS4; p.scanSOCKS5 = cfg.ScanSOCKS5; p.scanHTTP = cfg.ScanHTTP
	p.socks4Ports = cfg.SOCKS4Ports; p.socks5Ports = cfg.SOCKS5Ports; p.httpPorts = cfg.HTTPPorts
	p.targetHost = cfg.TargetHost; p.targetPort = cfg.TargetPort
	p.timeout = time.Duration(cfg.TimeoutSecs) * time.Second; if p.timeout <= 0 { p.timeout = 10 * time.Second }
	p.maxConcurrent = cfg.MaxConcurrent; if p.maxConcurrent <= 0 { p.maxConcurrent = 50 }
	p.sem = make(chan struct{}, p.maxConcurrent)
	p.glineDuration = cfg.GlineDuration; if p.glineDuration <= 0 { p.glineDuration = 86400 }
	p.glineReason = cfg.GlineReason; if p.glineReason == "" { p.glineReason = "Open proxy detected" }
	p.alertChannel = cfg.AlertChannel
	log.Printf("[%s] initialized S4=%v S5=%v HTTP=%v max=%d", p.Name(), p.scanSOCKS4, p.scanSOCKS5, p.scanHTTP, p.maxConcurrent)
	return nil
}

func (p *ProxyScan) RegisterHooks(hm *server.HookManager) {
	hm.Register(server.EventNick, func(s *server.Server, msg *ircv3.P10Message) {
		if !p.enabled { return }
		u := s.Network().GetUser(msg.Source); if u == nil || u.IP == "" { return }
		p.cacheMu.RLock()
		if t, ok := p.cache[u.IP]; ok && time.Since(t) < time.Hour { p.cacheMu.RUnlock(); return }
		p.cacheMu.RUnlock()
		go p.scan(s, u.IP, u.Host, u.Nick, u.Ident, msg.Source)
	})
}

func (p *ProxyScan) scan(s *server.Server, ip, host, nick, ident, numeric string) {
	atomic.AddInt64(&p.totalScans, 1)
	p.cacheMu.Lock(); p.cache[ip] = time.Now(); p.cacheMu.Unlock()
	type tgt struct{ proto string; port int }
	var targets []tgt
	if p.scanSOCKS4 { for _, port := range p.socks4Ports { targets = append(targets, tgt{"socks4", port}) } }
	if p.scanSOCKS5 { for _, port := range p.socks5Ports { targets = append(targets, tgt{"socks5", port}) } }
	if p.scanHTTP { for _, port := range p.httpPorts { targets = append(targets, tgt{"http", port}) } }
	for _, t := range targets {
		p.sem <- struct{}{}
		go func(proto string, port int) {
			defer func() { <-p.sem }()
			det := false
			switch proto {
			case "socks4": det = p.trySocks4(ip, port)
			case "socks5": det = p.trySocks5(ip, port)
			case "http": det = p.tryHTTP(ip, port)
			}
			if det {
				atomic.AddInt64(&p.totalDetects, 1)
				mask := "*@" + ip
				_ = s.SendP10(&ircv3.P10Message{Source: s.ServerNumeric(), Command: "GL", Params: []string{"*", "+" + mask, fmt.Sprintf("%d", p.glineDuration), p.glineReason}})
				msg := fmt.Sprintf("\x0304[PROXY]\x03 %s (%s@%s) %s:%d — glined", nick, ident, host, proto, port)
				if p.moo != nil && p.moo.pc != nil && p.alertChannel != "" { _ = s.SendPrivmsg(p.moo.pc.Numeric, p.alertChannel, msg) }
			}
		}(t.proto, t.port)
	}
}

func (p *ProxyScan) trySocks4(ip string, port int) bool {
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("%s:%d", ip, port), p.timeout); if err != nil { return false }
	defer conn.Close(); _ = conn.SetDeadline(time.Now().Add(p.timeout))
	tip := net.ParseIP(p.targetHost); if tip == nil { return false }
	req := []byte{0x04, 0x01, byte(p.targetPort >> 8), byte(p.targetPort & 0xff)}
	req = append(req, tip.To4()...); req = append(req, 0x00)
	if _, err = conn.Write(req); err != nil { return false }
	resp := make([]byte, 8); _, err = conn.Read(resp)
	return err == nil && len(resp) >= 2 && resp[1] == 0x5a
}

func (p *ProxyScan) trySocks5(ip string, port int) bool {
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("%s:%d", ip, port), p.timeout); if err != nil { return false }
	defer conn.Close(); _ = conn.SetDeadline(time.Now().Add(p.timeout))
	if _, err = conn.Write([]byte{0x05, 0x01, 0x00}); err != nil { return false }
	resp := make([]byte, 2); _, err = conn.Read(resp)
	return err == nil && len(resp) >= 2 && resp[0] == 0x05 && resp[1] == 0x00
}

func (p *ProxyScan) tryHTTP(ip string, port int) bool {
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("%s:%d", ip, port), p.timeout); if err != nil { return false }
	defer conn.Close(); _ = conn.SetDeadline(time.Now().Add(p.timeout))
	req := fmt.Sprintf("CONNECT %s:%d HTTP/1.1\r\nHost: %s:%d\r\n\r\n", p.targetHost, p.targetPort, p.targetHost, p.targetPort)
	if _, err = conn.Write([]byte(req)); err != nil { return false }
	resp := make([]byte, 64); n, err := conn.Read(resp)
	return err == nil && n >= 12 && (strings.HasPrefix(string(resp[:n]), "HTTP/1.1 200") || strings.HasPrefix(string(resp[:n]), "HTTP/1.0 200"))
}

func (p *ProxyScan) HandleMessage(s *server.Server, msg *ircv3.P10Message) {}
func (p *ProxyScan) Shutdown() { log.Printf("[%s] shutdown scans=%d detects=%d", p.Name(), atomic.LoadInt64(&p.totalScans), atomic.LoadInt64(&p.totalDetects)) }
