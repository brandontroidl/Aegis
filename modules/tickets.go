// Copyright (c) Cathexis Development (Aegis)
// SPDX-License-Identifier: GPL-2.0-only
//
// modules/tickets.go — Support ticket system.
//
// Ported from Rizon moo's tickets/ plugin. Users PM the Tickets bot with
// "OPEN <subject>" to file a help request. Opers see the queue with LIST,
// claim tickets with TAKE, resolve with CLOSE. Tickets persist in a SQLite
// database.

package modules

import (
	"database/sql"
	"fmt"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/brandontroidl/aegis/config"
	"github.com/brandontroidl/noesis/ircv3"
	"github.com/brandontroidl/noesis/server"
	_ "github.com/mattn/go-sqlite3"
)

type Ticket struct {
	ID       int64
	OpenedBy string // reporter nick!user@host
	Account  string // reporter account (if any)
	Subject  string
	State    string // "open" / "taken" / "closed"
	ClaimedBy string
	OpenedAt time.Time
	ClosedAt *time.Time
	Notes    string
}

type Tickets struct {
	storedCfg config.TicketsConfig
	pc        *server.PseudoClient
	db        *sql.DB
	mu        sync.Mutex
}

func NewTickets(cfg config.TicketsConfig) *Tickets { return &Tickets{storedCfg: cfg} }
func (t *Tickets) Name() string              { return "tickets" }

func (t *Tickets) Init(s *server.Server) error {
	cfg := t.storedCfg
	if !cfg.Enabled {
		log.Printf("[%s] disabled", t.Name())
		return nil
	}
	nick := cfg.Nick
	if nick == "" {
		nick = "Tickets"
	}
	ident := cfg.Ident
	if ident == "" {
		ident = "tickets"
	}
	gecos := cfg.Gecos
	if gecos == "" {
		gecos = "Support Ticket Service"
	}
	dbPath := cfg.Database
	if dbPath == "" {
		dbPath = "data/tickets.db"
	}
	db, err := sql.Open("sqlite3", dbPath)
	if err != nil {
		return fmt.Errorf("open tickets db: %w", err)
	}
	t.db = db
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS tickets(
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		opened_by TEXT NOT NULL,
		account TEXT,
		subject TEXT NOT NULL,
		state TEXT NOT NULL DEFAULT 'open',
		claimed_by TEXT,
		opened_at INTEGER NOT NULL,
		closed_at INTEGER,
		notes TEXT DEFAULT ''
	)`); err != nil {
		return err
	}

	pc, err := s.IntroducePseudoClient(nick, ident, s.Config().Server.Name, gecos, t)
	if err != nil {
		return fmt.Errorf("introduce %s: %w", nick, err)
	}
	t.pc = pc
	log.Printf("[%s] initialized as %s", t.Name(), nick)
	return nil
}

func (t *Tickets) HandleMessage(s *server.Server, msg *ircv3.P10Message) {
	if t.pc == nil || (msg.Command != "P" && msg.Command != "PRIVMSG") || len(msg.Params) < 2 {
		return
	}
	if !strings.EqualFold(msg.Params[0], t.pc.Nick) && !strings.EqualFold(msg.Params[0], t.pc.Numeric) {
		return
	}
	parts := strings.Fields(msg.Params[1])
	if len(parts) == 0 {
		return
	}
	cmd := strings.ToUpper(parts[0])
	target := msg.Source
	u := s.Network().GetUser(msg.Source)
	if u == nil {
		return
	}
	isOper := u.IsOper()

	switch cmd {
	case "HELP":
		lines := []string{
			"\x02Tickets\x02 — help request system.",
			"User commands:",
			"  OPEN <subject>   — file a new help request",
			"  MINE             — list your open tickets",
			"  STATUS <id>      — check status of one of your tickets",
		}
		if isOper {
			lines = append(lines,
				"Oper commands:",
				"  LIST             — list open tickets",
				"  TAKE <id>        — claim a ticket",
				"  NOTE <id> <text> — append a note to a ticket",
				"  CLOSE <id>       — resolve a ticket",
			)
		}
		for _, l := range lines {
			_ = s.SendNotice(t.pc.Numeric, target, l)
		}

	case "OPEN":
		if len(parts) < 2 {
			_ = s.SendNotice(t.pc.Numeric, target, "Usage: OPEN <subject>")
			return
		}
		subject := strings.Join(parts[1:], " ")
		mask := fmt.Sprintf("%s!%s@%s", u.Nick, u.Ident, u.Host)
		res, err := t.db.Exec(
			`INSERT INTO tickets(opened_by, account, subject, opened_at) VALUES(?, ?, ?, ?)`,
			mask, u.Account, subject, time.Now().Unix())
		if err != nil {
			_ = s.SendNotice(t.pc.Numeric, target, "DB error: "+err.Error())
			return
		}
		id, _ := res.LastInsertId()
		_ = s.SendNotice(t.pc.Numeric, target,
			fmt.Sprintf("Ticket #%d opened. An oper will respond shortly.", id))
		if t.storedCfg.AlertChannel != "" {
			_ = s.SendPrivmsg(t.pc.Numeric, t.storedCfg.AlertChannel,
				fmt.Sprintf("\x02[TICKET #%d]\x02 %s opened: %s", id, u.Nick, subject))
		}

	case "MINE":
		if u.Account == "" {
			_ = s.SendNotice(t.pc.Numeric, target, "Log in to an account to see your tickets.")
			return
		}
		rows, err := t.db.Query(`SELECT id, subject, state FROM tickets WHERE account = ? AND state != 'closed' ORDER BY id`, u.Account)
		if err != nil {
			return
		}
		defer rows.Close()
		found := false
		for rows.Next() {
			var id int64
			var subject, state string
			_ = rows.Scan(&id, &subject, &state)
			_ = s.SendNotice(t.pc.Numeric, target, fmt.Sprintf("  #%d [%s]  %s", id, state, subject))
			found = true
		}
		if !found {
			_ = s.SendNotice(t.pc.Numeric, target, "You have no open tickets.")
		}

	case "STATUS":
		if len(parts) < 2 {
			_ = s.SendNotice(t.pc.Numeric, target, "Usage: STATUS <id>")
			return
		}
		id, _ := strconv.ParseInt(parts[1], 10, 64)
		row := t.db.QueryRow(`SELECT opened_by, account, subject, state, claimed_by, opened_at FROM tickets WHERE id = ?`, id)
		var openedBy, account, subject, state, claimedBy string
		var openedAt int64
		if err := row.Scan(&openedBy, &account, &subject, &state, &claimedBy, &openedAt); err != nil {
			_ = s.SendNotice(t.pc.Numeric, target, "No such ticket.")
			return
		}
		// Non-opers can only see their own tickets
		if !isOper && account != u.Account {
			_ = s.SendNotice(t.pc.Numeric, target, "No such ticket.")
			return
		}
		claim := "unclaimed"
		if claimedBy != "" {
			claim = "claimed by " + claimedBy
		}
		_ = s.SendNotice(t.pc.Numeric, target,
			fmt.Sprintf("#%d [%s, %s] %s — opened %s by %s",
				id, state, claim, subject, time.Unix(openedAt, 0).Format("2006-01-02 15:04"), openedBy))

	case "LIST":
		if !isOper {
			_ = s.SendNotice(t.pc.Numeric, target, "Opers only.")
			return
		}
		rows, err := t.db.Query(`SELECT id, opened_by, subject, state, claimed_by FROM tickets WHERE state != 'closed' ORDER BY id`)
		if err != nil {
			return
		}
		defer rows.Close()
		count := 0
		for rows.Next() {
			var id int64
			var openedBy, subject, state, claimedBy string
			_ = rows.Scan(&id, &openedBy, &subject, &state, &claimedBy)
			claim := "unclaimed"
			if claimedBy != "" {
				claim = claimedBy
			}
			_ = s.SendNotice(t.pc.Numeric, target,
				fmt.Sprintf("  #%d [%s/%s] %s — %s", id, state, claim, openedBy, subject))
			count++
		}
		if count == 0 {
			_ = s.SendNotice(t.pc.Numeric, target, "No open tickets.")
		}

	case "TAKE", "CLAIM":
		if !isOper {
			_ = s.SendNotice(t.pc.Numeric, target, "Opers only.")
			return
		}
		if len(parts) < 2 {
			_ = s.SendNotice(t.pc.Numeric, target, "Usage: TAKE <id>")
			return
		}
		id, _ := strconv.ParseInt(parts[1], 10, 64)
		res, _ := t.db.Exec(`UPDATE tickets SET state = 'taken', claimed_by = ? WHERE id = ? AND state = 'open'`, u.Nick, id)
		n, _ := res.RowsAffected()
		if n == 0 {
			_ = s.SendNotice(t.pc.Numeric, target, "No such open ticket.")
			return
		}
		_ = s.SendNotice(t.pc.Numeric, target, fmt.Sprintf("Claimed #%d.", id))

	case "NOTE":
		if !isOper {
			_ = s.SendNotice(t.pc.Numeric, target, "Opers only.")
			return
		}
		if len(parts) < 3 {
			_ = s.SendNotice(t.pc.Numeric, target, "Usage: NOTE <id> <text>")
			return
		}
		id, _ := strconv.ParseInt(parts[1], 10, 64)
		note := strings.Join(parts[2:], " ")
		entry := fmt.Sprintf("[%s %s] %s\n", time.Now().Format("2006-01-02 15:04"), u.Nick, note)
		_, err := t.db.Exec(`UPDATE tickets SET notes = COALESCE(notes, '') || ? WHERE id = ?`, entry, id)
		if err != nil {
			_ = s.SendNotice(t.pc.Numeric, target, "DB error: "+err.Error())
			return
		}
		_ = s.SendNotice(t.pc.Numeric, target, "Note appended.")

	case "CLOSE", "RESOLVE":
		if !isOper {
			_ = s.SendNotice(t.pc.Numeric, target, "Opers only.")
			return
		}
		if len(parts) < 2 {
			_ = s.SendNotice(t.pc.Numeric, target, "Usage: CLOSE <id>")
			return
		}
		id, _ := strconv.ParseInt(parts[1], 10, 64)
		res, _ := t.db.Exec(`UPDATE tickets SET state = 'closed', closed_at = ? WHERE id = ? AND state != 'closed'`,
			time.Now().Unix(), id)
		n, _ := res.RowsAffected()
		if n == 0 {
			_ = s.SendNotice(t.pc.Numeric, target, "No such open ticket.")
			return
		}
		_ = s.SendNotice(t.pc.Numeric, target, fmt.Sprintf("Closed #%d.", id))
		if t.storedCfg.AlertChannel != "" {
			_ = s.SendPrivmsg(t.pc.Numeric, t.storedCfg.AlertChannel,
				fmt.Sprintf("\x02[TICKET #%d]\x02 closed by %s", id, u.Nick))
		}

	default:
		_ = s.SendNotice(t.pc.Numeric, target, "Unknown command. Use HELP.")
	}
}

func (t *Tickets) Shutdown() {
	if t.db != nil {
		_ = t.db.Close()
	}
}
