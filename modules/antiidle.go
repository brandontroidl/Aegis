// Copyright (c) Cathexis Development (Aegis)
// SPDX-License-Identifier: GPL-2.0-only
//
// modules/mod_antiidle.go — Anti-idle enforcement in oper channels.

package modules

import (
	"log"
	"strings"
	"sync"
	"time"

	"github.com/brandontroidl/aegis/config"
	"github.com/brandontroidl/noesis/ircv3"
	"github.com/brandontroidl/noesis/server"
)

type AntiIdle struct {
	storedCfg config.AntiIdleConfig
	enabled    bool
	channels   map[string]bool
	idleThresh time.Duration
	kickThresh time.Duration
	interval   time.Duration
	moo        *Moo
	mu         sync.Mutex
	activity   map[string]time.Time
}

func NewAntiIdle(cfg config.AntiIdleConfig) *AntiIdle { return &AntiIdle{storedCfg: cfg, channels: make(map[string]bool), activity: make(map[string]time.Time)} }
func (a *AntiIdle) Name() string { return "mod_antiidle" }
func (a *AntiIdle) SetMoo(m *Moo) { a.moo = m }

func (a *AntiIdle) Init(s *server.Server) error {
	cfg := a.storedCfg
	if !cfg.Enabled { log.Printf("[%s] disabled", a.Name()); return nil }
	a.enabled = true
	for _, ch := range cfg.Channels { a.channels[strings.ToLower(ch)] = true }
	a.idleThresh = time.Duration(cfg.IdleThresholdSecs) * time.Second; if a.idleThresh <= 0 { a.idleThresh = 3600 * time.Second }
	a.kickThresh = time.Duration(cfg.KickThresholdSecs) * time.Second
	a.interval = time.Duration(cfg.CheckIntervalSecs) * time.Second; if a.interval <= 0 { a.interval = 300 * time.Second }
	go a.checker(s)
	log.Printf("[%s] initialized %d channels idle=%ds", a.Name(), len(a.channels), int(a.idleThresh.Seconds()))
	return nil
}

func (a *AntiIdle) RegisterHooks(hm *server.HookManager) {
	hm.Register(server.EventJoin, func(s *server.Server, msg *ircv3.P10Message) {
		if !a.enabled { return }; a.mu.Lock(); a.activity[msg.Source] = time.Now(); a.mu.Unlock()
	})
}

func (a *AntiIdle) checker(s *server.Server) {
	for { time.Sleep(a.interval); if !a.enabled { return } }
}

func (a *AntiIdle) HandleMessage(s *server.Server, msg *ircv3.P10Message) {
	if !a.enabled || (msg.Command != "P" && msg.Command != "PRIVMSG") || len(msg.Params) < 1 { return }
	if a.channels[strings.ToLower(msg.Params[0])] { a.mu.Lock(); a.activity[msg.Source] = time.Now(); a.mu.Unlock() }
}

func (a *AntiIdle) Shutdown() { log.Printf("[%s] shutdown", a.Name()) }
