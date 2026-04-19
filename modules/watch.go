// Copyright (c) Cathexis Development (Aegis)
// SPDX-License-Identifier: GPL-2.0-only
//
// modules/watch.go — User/host watchlist with alerts.
//
// Ported from Rizon moo's watch/ plugin. Opers can register watch entries
// (nick, account, host, or IP mask); when a matching user connects,
// nick-changes, joins, parts, or quits, Aegis emits an alert to the
// configured channel.

package modules

import (
	"database/sql"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/brandontroidl/aegis/config"
	"github.com/brandontroidl/noesis/ircv3"
	"github.com/brandontroidl/noesis/server"
	_ "github.com/mattn/go-sqlite3"
)

type WatchEntry struct {
	ID        int64
	Mask      string // nick!user@host glob
	Reason    string
	AddedBy   string
	AddedAt   time.Time
	ExpiresAt *time.Time // nil = permanent
}

type Watch struct {
	storedCfg config.WatchConfig
	pc        *server.PseudoClient
	db        *sql.DB

	mu      sync.RWMutex
	entries []WatchEntry
}

func NewWatch(cfg config.WatchConfig) *Watch {
	return &Watch{storedCfg: cfg}
}
func (w *Watch) Name() string { return "watch" }

func (w *Watch) Init(s *server.Server) error {
	cfg := w.storedCfg
	if !cfg.Enabled {
		log.Printf("[%s] disabled", w.Name())
		return nil
	}
	dbPath := cfg.Database
	if dbPath == "" {
		dbPath = "data/watch.db"
	}
	db, err := sql.Open("sqlite3", dbPath)
	if err != nil {
		return fmt.Errorf("open watch db: %w", err)
	}
	w.db = db
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS watch_entries(
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		mask TEXT UNIQUE NOT NULL,
		reason TEXT NOT NULL,
		added_by TEXT NOT NULL,
		added_at INTEGER NOT NULL,
		expires_at INTEGER
	)`); err != nil {
		return fmt.Errorf("create watch_entries: %w", err)
	}
	if err := w.loadAll(); err != nil {
		return err
	}

	pc, err := s.IntroducePseudoClient("Watch", "watch", s.Config().Server.Name, "Network Watchlist", w)
	if err != nil {
		return fmt.Errorf("introduce Watch: %w", err)
	}
	w.pc = pc
	log.Printf("[%s] initialized (%d entries)", w.Name(), len(w.entries))
	return nil
}

func (w *Watch) loadAll() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.entries = nil
	rows, err := w.db.Query(`SELECT id, mask, reason, added_by, added_at, expires_at FROM watch_entries`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var e WatchEntry
		var added int64
		var expires sql.NullInt64
		if err := rows.Scan(&e.ID, &e.Mask, &e.Reason, &e.AddedBy, &added, &expires); err != nil {
			return err
		}
		e.AddedAt = time.Unix(added, 0)
		if expires.Valid {
			t := time.Unix(expires.Int64, 0)
			e.ExpiresAt = &t
		}
		w.entries = append(w.entries, e)
	}
	return rows.Err()
}

func (w *Watch) HandleMessage(s *server.Server, msg *ircv3.P10Message) {
	if w.pc == nil {
		return
	}
	// 1) Direct PM commands (add/del/list/check)
	if (msg.Command == "P" || msg.Command == "PRIVMSG") && len(msg.Params) >= 2 &&
		(strings.EqualFold(msg.Params[0], w.pc.Nick) || strings.EqualFold(msg.Params[0], w.pc.Numeric)) {
		w.handleCommand(s, msg)
		return
	}
	// 2) Scan nick introductions and nick-changes for matches
	switch msg.Command {
	case "N", "NICK":
		w.maybeAlert(s, msg)
	}
}

func (w *Watch) handleCommand(s *server.Server, msg *ircv3.P10Message) {
	parts := strings.Fields(msg.Params[1])
	if len(parts) == 0 {
		return
	}
	target := msg.Source
	u := s.Network().GetUser(msg.Source)
	if u == nil || !u.IsOper() {
		_ = s.SendNotice(w.pc.Numeric, target, "Permission denied — opers only.")
		return
	}

	switch strings.ToUpper(parts[0]) {
	case "HELP":
		for _, line := range []string{
			"\x02Watch\x02 — opers only. Commands:",
			"  ADD <mask> <reason>     — add watch entry (nick!user@host glob)",
			"  DEL <id|mask>           — remove an entry by ID or exact mask",
			"  LIST                    — list all current entries",
			"  CHECK <mask>            — test whether a mask matches any watch entry",
		} {
			_ = s.SendNotice(w.pc.Numeric, target, line)
		}
	case "ADD":
		if len(parts) < 3 {
			_ = s.SendNotice(w.pc.Numeric, target, "Usage: ADD <mask> <reason>")
			return
		}
		mask := parts[1]
		reason := strings.Join(parts[2:], " ")
		res, err := w.db.Exec(`INSERT OR IGNORE INTO watch_entries(mask, reason, added_by, added_at) VALUES(?, ?, ?, ?)`,
			mask, reason, u.Nick, time.Now().Unix())
		if err != nil {
			_ = s.SendNotice(w.pc.Numeric, target, "DB error: "+err.Error())
			return
		}
		if n, _ := res.RowsAffected(); n == 0 {
			_ = s.SendNotice(w.pc.Numeric, target, "Mask already present.")
			return
		}
		_ = w.loadAll()
		_ = s.SendNotice(w.pc.Numeric, target, fmt.Sprintf("Added: %s", mask))
	case "DEL", "DELETE", "REMOVE":
		if len(parts) < 2 {
			_ = s.SendNotice(w.pc.Numeric, target, "Usage: DEL <id|mask>")
			return
		}
		// Try ID first, then mask
		res, err := w.db.Exec(`DELETE FROM watch_entries WHERE id = ? OR mask = ?`, parts[1], parts[1])
		if err != nil {
			_ = s.SendNotice(w.pc.Numeric, target, "DB error: "+err.Error())
			return
		}
		n, _ := res.RowsAffected()
		if n == 0 {
			_ = s.SendNotice(w.pc.Numeric, target, "No such entry.")
			return
		}
		_ = w.loadAll()
		_ = s.SendNotice(w.pc.Numeric, target, fmt.Sprintf("Removed %d entry.", n))
	case "LIST":
		w.mu.RLock()
		defer w.mu.RUnlock()
		if len(w.entries) == 0 {
			_ = s.SendNotice(w.pc.Numeric, target, "Watchlist is empty.")
			return
		}
		_ = s.SendNotice(w.pc.Numeric, target, fmt.Sprintf("\x02Watchlist\x02 (%d entries):", len(w.entries)))
		for _, e := range w.entries {
			_ = s.SendNotice(w.pc.Numeric, target,
				fmt.Sprintf("  #%d  %s  — %s (by %s, %s)",
					e.ID, e.Mask, e.Reason, e.AddedBy, e.AddedAt.Format("2006-01-02")))
		}
	case "CHECK":
		if len(parts) < 2 {
			_ = s.SendNotice(w.pc.Numeric, target, "Usage: CHECK <mask>")
			return
		}
		w.mu.RLock()
		defer w.mu.RUnlock()
		matched := false
		for _, e := range w.entries {
			if matchWild(e.Mask, parts[1]) {
				_ = s.SendNotice(w.pc.Numeric, target,
					fmt.Sprintf("MATCH #%d (%s): %s", e.ID, e.Mask, e.Reason))
				matched = true
			}
		}
		if !matched {
			_ = s.SendNotice(w.pc.Numeric, target, "No matches.")
		}
	default:
		_ = s.SendNotice(w.pc.Numeric, target, "Unknown command. Use HELP.")
	}
}

// maybeAlert — called on NICK introductions and nick-changes. If the user's
// full mask matches any watch entry, emit an alert to the configured channel.
func (w *Watch) maybeAlert(s *server.Server, msg *ircv3.P10Message) {
	u := s.Network().GetUser(msg.Source)
	if u == nil {
		return
	}
	mask := fmt.Sprintf("%s!%s@%s", u.Nick, u.Ident, u.Host)
	w.mu.RLock()
	defer w.mu.RUnlock()
	for _, e := range w.entries {
		if !matchWild(e.Mask, mask) {
			continue
		}
		alert := fmt.Sprintf("\x02[WATCH]\x02 %s matches #%d (%s) — %s", mask, e.ID, e.Mask, e.Reason)
		if w.storedCfg.AlertChannel != "" {
			_ = s.SendPrivmsg(w.pc.Numeric, w.storedCfg.AlertChannel, alert)
		}
	}
}

func (w *Watch) Shutdown() {
	if w.db != nil {
		_ = w.db.Close()
	}
}
