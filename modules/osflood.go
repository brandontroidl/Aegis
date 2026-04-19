// Copyright (c) Cathexis Development (Aegis)
// SPDX-License-Identifier: GPL-2.0-only
//
// modules/mod_osflood.go — OperServ flood detection.

package modules

import (
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/brandontroidl/aegis/config"
	"github.com/brandontroidl/noesis/ircv3"
	"github.com/brandontroidl/noesis/server"
)

type OSFlood struct {
	storedCfg config.OSFloodConfig
	enabled      bool
	threshold    int
	window       time.Duration
	alertChannel string
	moo          *Moo
	mu           sync.Mutex
	counters     map[string][]time.Time
}

func NewOSFlood(cfg config.OSFloodConfig) *OSFlood { return &OSFlood{storedCfg: cfg, counters: make(map[string][]time.Time)} }
func (o *OSFlood) Name() string { return "mod_osflood" }
func (o *OSFlood) SetMoo(m *Moo) { o.moo = m }

func (o *OSFlood) Init(s *server.Server) error {
	cfg := o.storedCfg
	if !cfg.Enabled { log.Printf("[%s] disabled", o.Name()); return nil }
	o.enabled = true
	o.threshold = cfg.Threshold; if o.threshold <= 0 { o.threshold = 50 }
	o.window = time.Duration(cfg.WindowSecs) * time.Second; if o.window <= 0 { o.window = 60 * time.Second }
	o.alertChannel = cfg.AlertChannel
	log.Printf("[%s] initialized thresh=%d window=%ds", o.Name(), o.threshold, int(o.window.Seconds()))
	return nil
}

func (o *OSFlood) RecordEvent(s *server.Server, source string) {
	if !o.enabled { return }
	now := time.Now(); o.mu.Lock(); defer o.mu.Unlock()
	o.counters[source] = append(o.counters[source], now)
	cutoff := now.Add(-o.window); ts := o.counters[source]; i := 0
	for i < len(ts) && ts[i].Before(cutoff) { i++ }
	o.counters[source] = ts[i:]
	if len(o.counters[source]) >= o.threshold {
		if o.moo != nil && o.moo.pc != nil && o.alertChannel != "" {
			_ = s.SendPrivmsg(o.moo.pc.Numeric, o.alertChannel, fmt.Sprintf("\x0304[OSFLOOD]\x03 %s: %d in %ds", source, len(o.counters[source]), int(o.window.Seconds())))
		}
		o.counters[source] = nil
	}
}

func (o *OSFlood) RegisterHooks(hm *server.HookManager) {}
func (o *OSFlood) HandleMessage(s *server.Server, msg *ircv3.P10Message) {}
func (o *OSFlood) Shutdown() { log.Printf("[%s] shutdown", o.Name()) }
