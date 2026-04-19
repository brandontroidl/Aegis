// Copyright (c) Cathexis Development (Aegis)
// SPDX-License-Identifier: GPL-2.0-only
//
// modules/mod_dnsbl.go — DNS blacklist checking on connect.

package modules

import (
	"database/sql"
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

	_ "github.com/mattn/go-sqlite3"
)

type DNSBL struct {
	storedCfg config.DNSBLConfig
	enabled       bool
	zones         []dnsblZone
	warnThresh    int
	glineThresh   int
	glineDuration int
	glineReason   string
	cacheTTL      time.Duration
	alertChannel  string
	totalChecks   int64
	totalHits     int64
	totalGlines   int64
	cacheMu       sync.RWMutex
	cache         map[string]*dnsblCacheEntry
	cacheDB       *sql.DB
	moo           *Moo
}

type dnsblZone struct{ zone string; weight int; description string; mask int }
type dnsblCacheEntry struct{ Score int; Expires time.Time }

func NewDNSBL(cfg config.DNSBLConfig) *DNSBL { return &DNSBL{storedCfg: cfg, cache: make(map[string]*dnsblCacheEntry)} }
func (d *DNSBL) Name() string { return "mod_dnsbl" }
func (d *DNSBL) SetMoo(m *Moo) { d.moo = m }

func (d *DNSBL) Init(s *server.Server) error {
	cfg := d.storedCfg
	if !cfg.Enabled { log.Printf("[%s] disabled", d.Name()); return nil }
	d.enabled = true
	for _, z := range cfg.Zones { d.zones = append(d.zones, dnsblZone{z.Zone, z.Weight, z.Description, z.Mask}) }
	d.warnThresh = cfg.WarnThreshold; if d.warnThresh <= 0 { d.warnThresh = 3 }
	d.glineThresh = cfg.GlineThreshold; if d.glineThresh <= 0 { d.glineThresh = 8 }
	d.glineDuration = cfg.GlineDuration; if d.glineDuration <= 0 { d.glineDuration = 86400 }
	d.glineReason = cfg.GlineReason; if d.glineReason == "" { d.glineReason = "Listed in DNS blacklist" }
	d.cacheTTL = time.Duration(cfg.CacheTTLSecs) * time.Second; if d.cacheTTL <= 0 { d.cacheTTL = 3600 * time.Second }
	d.alertChannel = cfg.AlertChannel
	if cfg.CacheDatabase != "" {
		db, err := sql.Open("sqlite3", cfg.CacheDatabase)
		if err == nil { d.cacheDB = db; _, _ = db.Exec(`CREATE TABLE IF NOT EXISTS dnsbl_cache (ip TEXT PRIMARY KEY, score INTEGER, expires TEXT)`) }
	}
	log.Printf("[%s] initialized %d zones warn=%d gline=%d", d.Name(), len(d.zones), d.warnThresh, d.glineThresh)
	return nil
}

func (d *DNSBL) RegisterHooks(hm *server.HookManager) {
	hm.Register(server.EventNick, func(s *server.Server, msg *ircv3.P10Message) {
		if !d.enabled { return }
		u := s.Network().GetUser(msg.Source); if u == nil || u.IP == "" { return }
		go d.checkIP(s, u.IP, u.Host, u.Nick, u.Ident, msg.Source)
	})
}

func (d *DNSBL) checkIP(s *server.Server, ip, host, nick, ident, numeric string) {
	atomic.AddInt64(&d.totalChecks, 1)
	d.cacheMu.RLock()
	if e, ok := d.cache[ip]; ok && time.Now().Before(e.Expires) { d.cacheMu.RUnlock(); return }
	d.cacheMu.RUnlock()
	rev := reverseIP(ip); if rev == "" { return }
	score := 0; var hits []string
	for _, z := range d.zones {
		addrs, err := net.LookupHost(rev + "." + z.zone)
		if err != nil || len(addrs) == 0 { continue }
		if z.mask > 0 {
			matched := false
			for _, a := range addrs { p := strings.Split(a, "."); if len(p) == 4 { var o int; fmt.Sscanf(p[3], "%d", &o); if o&z.mask != 0 { matched = true } } }
			if !matched { continue }
		}
		score += z.weight; hits = append(hits, fmt.Sprintf("%s(w%d)", z.zone, z.weight))
	}
	d.cacheMu.Lock(); d.cache[ip] = &dnsblCacheEntry{score, time.Now().Add(d.cacheTTL)}; d.cacheMu.Unlock()
	if score == 0 { return }
	atomic.AddInt64(&d.totalHits, 1)
	if score >= d.glineThresh {
		atomic.AddInt64(&d.totalGlines, 1)
		mask := "*@" + ip
		_ = s.SendP10(&ircv3.P10Message{Source: s.ServerNumeric(), Command: "GL", Params: []string{"*", "+" + mask, fmt.Sprintf("%d", d.glineDuration), d.glineReason}})
		d.alert(s, fmt.Sprintf("\x0304[DNSBL GLINE]\x03 %s (%s@%s) score %d — %s", nick, ident, host, score, strings.Join(hits, ", ")))
	} else if score >= d.warnThresh {
		d.alert(s, fmt.Sprintf("\x0307[DNSBL WARN]\x03 %s (%s@%s) score %d: %s", nick, ident, host, score, strings.Join(hits, ", ")))
	}
}

func (d *DNSBL) alert(s *server.Server, msg string) {
	if d.moo != nil && d.moo.pc != nil && d.alertChannel != "" { _ = s.SendPrivmsg(d.moo.pc.Numeric, d.alertChannel, msg) }
}

func reverseIP(ip string) string {
	p := strings.Split(ip, "."); if len(p) != 4 { return "" }
	return p[3] + "." + p[2] + "." + p[1] + "." + p[0]
}

func (d *DNSBL) HandleMessage(s *server.Server, msg *ircv3.P10Message) {}
func (d *DNSBL) Shutdown() {
	if d.cacheDB != nil { _ = d.cacheDB.Close() }
	log.Printf("[%s] shutdown checks=%d hits=%d glines=%d", d.Name(), atomic.LoadInt64(&d.totalChecks), atomic.LoadInt64(&d.totalHits), atomic.LoadInt64(&d.totalGlines))
}
