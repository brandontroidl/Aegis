// Copyright (c) Cathexis Development (Aegis)
// SPDX-License-Identifier: GPL-2.0-only
//
// modules/mod_mxbl.go — Mail exchanger blacklist checker.

package modules

import (
	"log"
	"net"
	"strings"

	"github.com/brandontroidl/aegis/config"
	"github.com/brandontroidl/noesis/ircv3"
	"github.com/brandontroidl/noesis/server"
)

type MXBL struct {
	storedCfg config.MXBLConfig
	enabled   bool
	domains   map[string]bool
	alertChan string
	moo       *Moo
}

func NewMXBL(cfg config.MXBLConfig) *MXBL { return &MXBL{storedCfg: cfg, domains: make(map[string]bool)} }
func (m *MXBL) Name() string { return "mod_mxbl" }
func (m *MXBL) SetMoo(mo *Moo) { m.moo = mo }

func (m *MXBL) Init(s *server.Server) error {
	cfg := m.storedCfg
	if !cfg.Enabled { log.Printf("[%s] disabled", m.Name()); return nil }
	m.enabled = true
	for _, d := range cfg.BlacklistedDomains { m.domains[strings.ToLower(d)] = true }
	m.alertChan = cfg.AlertChannel
	log.Printf("[%s] initialized %d domains", m.Name(), len(m.domains))
	return nil
}

func (m *MXBL) CheckDomain(domain string) (bool, string) {
	if !m.enabled { return false, "" }
	mxs, err := net.LookupMX(domain); if err != nil { return false, "" }
	for _, mx := range mxs {
		h := strings.ToLower(strings.TrimSuffix(mx.Host, "."))
		if m.domains[h] { return true, h }
		parts := strings.SplitN(h, ".", 2)
		if len(parts) == 2 && m.domains[parts[1]] { return true, parts[1] }
	}
	return false, ""
}

func (m *MXBL) RegisterHooks(hm *server.HookManager) {}
func (m *MXBL) HandleMessage(s *server.Server, msg *ircv3.P10Message) {}
func (m *MXBL) Shutdown() { log.Printf("[%s] shutdown", m.Name()) }
