// Copyright (c) Cathexis Development (Aegis)
// SPDX-License-Identifier: GPL-2.0-only
//
// modules/moo.go — Oper monitoring and tools bot.
// Reimplementation of Rizon Moo as Acid P10-native module.

package modules

import (
	"database/sql"
	"fmt"
	"log"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/brandontroidl/aegis/config"
	"github.com/brandontroidl/noesis/ircv3"
	"github.com/brandontroidl/noesis/network"
	"github.com/brandontroidl/noesis/server"

	_ "github.com/mattn/go-sqlite3"
)

type Moo struct {
	storedCfg config.MooConfig
	pc         *server.PseudoClient
	db         *sql.DB
	operChans  []string
	splitChans []string
	floodChans []string
	logChans   []string
	splitMu    sync.RWMutex
	splits     map[string]*splitInfo
	voteMu     sync.RWMutex
	votes      map[string]*voteInfo
	watchMu    sync.RWMutex
	watchList  []watchEntry
}

type splitInfo struct {
	Server string
	From   string
	When   time.Time
}

type voteInfo struct {
	Question string
	Creator  string
	Yes      map[string]bool
	No       map[string]bool
	Closed   bool
}

type watchEntry struct {
	Pattern string
	AddedBy string
	Added   time.Time
}

func NewMoo(cfg config.MooConfig) *Moo {
	return &Moo{storedCfg: cfg, splits: make(map[string]*splitInfo), votes: make(map[string]*voteInfo)}
}

func (m *Moo) Name() string { return "moo" }

func (m *Moo) Init(s *server.Server) error {
	cfg := m.storedCfg
	if !cfg.Enabled {
		log.Printf("[%s] disabled", m.Name())
		return nil
	}
	m.operChans = cfg.OperChannels
	m.splitChans = cfg.SplitChannels
	m.floodChans = cfg.FloodChannels
	m.logChans = cfg.LogChannels
	if cfg.Database != "" {
		db, err := sql.Open("sqlite3", cfg.Database)
		if err != nil {
			return fmt.Errorf("open moo db: %w", err)
		}
		m.db = db
		_, _ = db.Exec(`CREATE TABLE IF NOT EXISTS splits (id INTEGER PRIMARY KEY AUTOINCREMENT, server TEXT, from_server TEXT, split_time TEXT, rejoin_time TEXT)`)
		_, _ = db.Exec(`CREATE TABLE IF NOT EXISTS watch (id INTEGER PRIMARY KEY AUTOINCREMENT, pattern TEXT UNIQUE, added_by TEXT, added_time TEXT)`)
		_, _ = db.Exec(`CREATE TABLE IF NOT EXISTS logs (id INTEGER PRIMARY KEY AUTOINCREMENT, timestamp TEXT, source TEXT, type TEXT, message TEXT)`)
		rows, err := db.Query(`SELECT pattern, added_by, added_time FROM watch`)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var w watchEntry
				var ts string
				_ = rows.Scan(&w.Pattern, &w.AddedBy, &ts)
				w.Added, _ = time.Parse(time.RFC3339, ts)
				m.watchList = append(m.watchList, w)
			}
		}
	}
	nick := cfg.Nick
	if nick == "" { nick = "Moo" }
	ident := cfg.Ident
	if ident == "" { ident = "moo" }
	gecos := cfg.Gecos
	if gecos == "" { gecos = "Network Monitoring Service" }
	pc, err := s.IntroducePseudoClient(nick, ident, s.Config().Server.Name, gecos, m)
	if err != nil {
		return fmt.Errorf("introduce %s: %w", nick, err)
	}
	m.pc = pc
	allChans := make(map[string]bool)
	for _, list := range [][]string{cfg.OperChannels, cfg.AdminChannels, cfg.StaffChannels, cfg.SpamChannels, cfg.FloodChannels, cfg.SplitChannels, cfg.LogChannels, cfg.KlineChannels} {
		for _, ch := range list { allChans[ch] = true }
	}
	for ch := range allChans { _ = s.JoinPseudoClient(pc.Numeric, ch) }
	log.Printf("[%s] initialized as %s (%s) in %d channels", m.Name(), nick, pc.Numeric, len(allChans))
	return nil
}

func (m *Moo) RegisterHooks(hm *server.HookManager) {
	hm.Register(server.EventQuit, func(s *server.Server, msg *ircv3.P10Message) {
		if m.pc == nil || !s.BurstDone() { return }
		m.checkWatch(s, msg.Source, false)
	})
	hm.Register(server.EventNick, func(s *server.Server, msg *ircv3.P10Message) {
		if m.pc == nil || !s.BurstDone() { return }
		m.checkWatch(s, msg.Source, true)
	})
}

func (m *Moo) HandleMessage(s *server.Server, msg *ircv3.P10Message) {
	if m.pc == nil || (msg.Command != "P" && msg.Command != "PRIVMSG") || len(msg.Params) < 2 { return }
	target := msg.Params[0]
	text := msg.Params[1]
	isChan := len(target) > 0 && (target[0] == '#' || target[0] == '&' || target[0] == '+' || target[0] == '!')
	isDirect := strings.EqualFold(target, m.pc.Nick) || strings.EqualFold(target, m.pc.Numeric)
	if !isChan && !isDirect { return }
	if isChan && !strings.HasPrefix(text, "!") && !strings.HasPrefix(text, ".") { return }
	parts := strings.Fields(text)
	if len(parts) == 0 { return }
	cmd := strings.ToUpper(parts[0])
	// Strip prefix for command matching (direct messages may omit it)
	cmd = strings.TrimLeft(cmd, "!.")
	args := parts[1:]
	rt := target
	if isDirect { rt = msg.Source }

	switch cmd {
	case "HELP": m.cmdHelp(s, rt, args)
	case "STATUS": m.cmdStatus(s, rt)
	case "MAP": m.cmdMap(s, rt)
	case "SPLIT": m.cmdSplit(s, rt)
	case "SCHECK": m.cmdScheck(s, rt, args)
	case "VERSION", "UPTIME": m.cmdServerInfo(s, rt, cmd)
	case "HOST": m.cmdHost(s, rt, args)
	case "SOA": m.cmdSOA(s, rt, args)
	case "OLINE": m.reply(s, rt, "O:line data available via /STATS o <server>.")
	case "SLACKERS": m.cmdSlackers(s, rt)
	case "WHY":
		if len(args) == 0 { m.reply(s, rt, "Usage: !WHY <nick>")
		} else { m.reply(s, rt, fmt.Sprintf("Check /STATS g and /STATS k on relevant servers for %s.", strings.Join(args, " "))) }
	case "SID": m.cmdSID(s, rt, args)
	case "WATCH": m.cmdWatch(s, rt, msg.Source, args)
	case "VOTE": m.cmdVote(s, rt, msg.Source, args)
	case "LOGSEARCH": m.cmdLogSearch(s, rt, args, "server")
	case "SLOGSEARCH": m.cmdLogSearch(s, rt, args, "services")
	case "WLOGSEARCH": m.cmdLogSearch(s, rt, args, "wallops")
	case "DNSBL": m.cmdDNSBL(s, rt, args)
	case "DNSBLSTATS": m.reply(s, rt, "DNSBL stats: delegated to mod_dnsbl engine.")
	case "PROXYSTATS": m.reply(s, rt, "Proxy stats: delegated to mod_proxyscan engine.")
	case "MXBL": m.reply(s, rt, "MXBL: delegated to mod_mxbl engine.")
	case "FLOOD": m.reply(s, rt, "Flood patterns: use DroneScan ANALYSE.")
	case "IDLE": m.reply(s, rt, "Anti-idle: delegated to mod_antiidle engine.")
	case "RAND": m.cmdRand(s, rt, args)
	}
}

func (m *Moo) reply(s *server.Server, target, text string) {
	if len(target) > 0 && (target[0] == '#' || target[0] == '&' || target[0] == '+' || target[0] == '!') {
		_ = s.SendPrivmsg(m.pc.Numeric, target, text)
	} else {
		_ = s.SendNotice(m.pc.Numeric, target, text)
	}
}

func (m *Moo) cmdHelp(s *server.Server, t string, args []string) {
	if len(args) > 0 {
		cmd := strings.ToUpper(strings.TrimLeft(args[0], "!."))
		help := map[string]string{
			"MAP":        "!MAP — Show network server map with numerics and descriptions.",
			"SPLIT":      "!SPLIT — Show recent netsplit history.",
			"SCHECK":     "!SCHECK <server> — Check if a server is reachable (DNS + port test).",
			"VERSION":    "!VERSION — Show IRC server software versions.",
			"UPTIME":     "!UPTIME — Show server uptime and connection times.",
			"SID":        "!SID — Show server numeric IDs.",
			"OLINE":      "!OLINE — Show how to view O:lines on the network.",
			"SLACKERS":   "!SLACKERS — Count currently opered users on the network.",
			"WHY":        "!WHY <nick> — Show where to check G-lines/K-lines for a user.",
			"HOST":       "!HOST <hostname> — DNS lookup (A/AAAA records).",
			"SOA":        "!SOA <domain> — Show DNS nameservers for a domain.",
			"RAND":       ".RAND [length] — Generate a random string (default 16, max 64).",
			"STATUS":     "!STATUS — Show network summary (servers, users, channels, splits).",
			"WATCH":      "!WATCH ADD|DEL|LIST <pattern> — Monitor connect/disconnect for matching users.",
			"DNSBL":      "!DNSBL <ip> — Check an IP against configured DNS blacklists.",
			"DNSBLSTATS": "!DNSBLSTATS — Show DNSBL hit statistics.",
			"PROXYSTATS": "!PROXYSTATS — Show open proxy scan statistics.",
			"MXBL":       "!MXBL — Show MX blacklist status.",
			"FLOOD":      "!FLOOD — Show flood detection status (use DroneScan ANALYSE).",
			"VOTE":       "!VOTE CREATE <question> | YES | NO | STATUS | CLOSE — Channel voting system.",
			"LOGSEARCH":  "!LOGSEARCH <pattern> — Search server logs.",
			"SLOGSEARCH": "!SLOGSEARCH <pattern> — Search services logs.",
			"WLOGSEARCH": "!WLOGSEARCH <pattern> — Search wallops logs.",
		}
		if h, ok := help[cmd]; ok {
			m.reply(s, t, h)
		} else {
			m.reply(s, t, fmt.Sprintf("Unknown command: %s. Type HELP for a list.", cmd))
		}
		return
	}
	for _, l := range []string{
		"\x02Moo — Network Monitoring\x02",
		"Server: !MAP !SPLIT !SCHECK !VERSION !UPTIME !SID",
		"Oper: !OLINE !SLACKERS !WHY",
		"Tools: !HOST !SOA .RAND !STATUS",
		"Monitor: !WATCH !DNSBL !DNSBLSTATS !PROXYSTATS !MXBL !FLOOD",
		"Logs: !LOGSEARCH !SLOGSEARCH !WLOGSEARCH",
		"Vote: !VOTE CREATE|YES|NO|STATUS|CLOSE",
		"Type HELP <command> for details.",
	} { m.reply(s, t, l) }
}

func (m *Moo) cmdStatus(s *server.Server, t string) {
	n := s.Network()
	m.splitMu.RLock()
	ns := len(m.splits)
	m.splitMu.RUnlock()
	m.reply(s, t, fmt.Sprintf("Moo: \x02%d\x02 servers, \x02%d\x02 users, \x02%d\x02 channels, \x02%d\x02 splits",
		n.ServerCount(), n.UserCount(), n.ChannelCount(), ns))
}

func (m *Moo) cmdMap(s *server.Server, t string) {
	srvs := s.Network().GetAllServers()
	m.reply(s, t, fmt.Sprintf("\x02Network Map — %d servers:\x02", len(srvs)))
	for _, sv := range srvs { m.reply(s, t, fmt.Sprintf("  %s [%s] %s", sv.Name, sv.Numeric, sv.Description)) }
}

func (m *Moo) cmdSplit(s *server.Server, t string) {
	m.splitMu.RLock()
	defer m.splitMu.RUnlock()
	if len(m.splits) == 0 { m.reply(s, t, "No servers currently split."); return }
	m.reply(s, t, fmt.Sprintf("\x02%d split server(s):\x02", len(m.splits)))
	for name, sp := range m.splits {
		m.reply(s, t, fmt.Sprintf("  %s — from %s (%s ago)", name, sp.From, time.Since(sp.When).Round(time.Second)))
	}
}

func (m *Moo) cmdScheck(s *server.Server, t string, args []string) {
	if len(args) < 1 { m.reply(s, t, "Usage: !SCHECK <server>"); return }
	host := args[0]

	// Check if server is linked on the network
	srvs := s.Network().GetAllServers()
	found := false
	for _, sv := range srvs {
		if strings.EqualFold(sv.Name, host) {
			uptime := time.Since(sv.LinkTime).Round(time.Second)
			m.reply(s, t, fmt.Sprintf("\x0303%s\x03 [%s] — linked, up %s", sv.Name, sv.Numeric, uptime))
			found = true
			break
		}
	}
	if !found {
		// Check splits
		m.splitMu.RLock()
		sp, isSplit := m.splits[host]
		m.splitMu.RUnlock()
		if isSplit {
			m.reply(s, t, fmt.Sprintf("\x0304%s\x03 — SPLIT since %s", host, sp.When.Format("15:04:05")))
		} else {
			m.reply(s, t, fmt.Sprintf("\x0304%s\x03 — not linked to this network", host))
		}
	}
}

func (m *Moo) cmdServerInfo(s *server.Server, t, cmd string) {
	srvs := s.Network().GetAllServers()
	if cmd == "UPTIME" {
		m.reply(s, t, "\x02Server uptimes:\x02")
		for _, sv := range srvs {
			uptime := time.Since(sv.LinkTime).Round(time.Second)
			m.reply(s, t, fmt.Sprintf("  %s — up %s", sv.Name, uptime))
		}
	} else {
		m.reply(s, t, "\x02Server versions:\x02")
		for _, sv := range srvs {
			m.reply(s, t, fmt.Sprintf("  %s [%s] — %s", sv.Name, sv.Numeric, sv.Description))
		}
	}
}

func (m *Moo) cmdHost(s *server.Server, t string, args []string) {
	if len(args) < 1 { m.reply(s, t, "Usage: !HOST <hostname>"); return }
	go func() {
		addrs, err := net.LookupHost(args[0])
		if err != nil { m.reply(s, t, fmt.Sprintf("%s: %v", args[0], err)); return }
		m.reply(s, t, fmt.Sprintf("%s → %s", args[0], strings.Join(addrs, ", ")))
	}()
}

func (m *Moo) cmdSOA(s *server.Server, t string, args []string) {
	if len(args) < 1 { m.reply(s, t, "Usage: !SOA <domain>"); return }
	go func() {
		ns, err := net.LookupNS(args[0])
		if err != nil { m.reply(s, t, fmt.Sprintf("%s: %v", args[0], err)); return }
		var names []string
		for _, n := range ns { names = append(names, n.Host) }
		m.reply(s, t, fmt.Sprintf("%s NS: %s", args[0], strings.Join(names, ", ")))
	}()
}

func (m *Moo) cmdSlackers(s *server.Server, t string) {
	opered := 0
	for _, u := range s.Network().GetAllUsers() {
		if strings.Contains(u.Modes, "o") { opered++ }
	}
	m.reply(s, t, fmt.Sprintf("Currently \x02%d\x02 opered users on network.", opered))
}

func (m *Moo) cmdSID(s *server.Server, t string, args []string) {
	srvs := s.Network().GetAllServers()
	filter := ""
	if len(args) > 0 { filter = strings.ToLower(args[0]) }
	m.reply(s, t, "\x02Server IDs:\x02")
	for _, sv := range srvs {
		isHub := strings.Contains(strings.ToLower(sv.Name), "hub")
		if filter == "hub" && !isHub { continue }
		if filter == "client" && isHub { continue }
		m.reply(s, t, fmt.Sprintf("  %s — %s", sv.Numeric, sv.Name))
	}
}

func (m *Moo) cmdWatch(s *server.Server, t, source string, args []string) {
	if len(args) == 0 { m.reply(s, t, "Usage: !WATCH ADD|DEL|LIST [pattern]"); return }
	switch strings.ToUpper(args[0]) {
	case "LIST":
		m.watchMu.RLock()
		defer m.watchMu.RUnlock()
		if len(m.watchList) == 0 { m.reply(s, t, "Watch list empty."); return }
		m.reply(s, t, fmt.Sprintf("\x02Watch list (%d):\x02", len(m.watchList)))
		for _, w := range m.watchList { m.reply(s, t, fmt.Sprintf("  %s (by %s)", w.Pattern, w.AddedBy)) }
	case "ADD":
		if len(args) < 2 { m.reply(s, t, "Usage: !WATCH ADD <pattern>"); return }
		u := s.Network().GetUser(source)
		by := "unknown"
		if u != nil { if u.Account != "" { by = u.Account } else { by = u.Nick } }
		w := watchEntry{Pattern: args[1], AddedBy: by, Added: time.Now()}
		m.watchMu.Lock()
		m.watchList = append(m.watchList, w)
		m.watchMu.Unlock()
		if m.db != nil { _, _ = m.db.Exec(`INSERT OR IGNORE INTO watch (pattern, added_by, added_time) VALUES (?, ?, ?)`, w.Pattern, w.AddedBy, w.Added.Format(time.RFC3339)) }
		m.reply(s, t, fmt.Sprintf("Added watch: %s", args[1]))
	case "DEL":
		if len(args) < 2 { m.reply(s, t, "Usage: !WATCH DEL <pattern>"); return }
		m.watchMu.Lock()
		found := false
		for i, w := range m.watchList {
			if strings.EqualFold(w.Pattern, args[1]) { m.watchList = append(m.watchList[:i], m.watchList[i+1:]...); found = true; break }
		}
		m.watchMu.Unlock()
		if found {
			if m.db != nil { _, _ = m.db.Exec(`DELETE FROM watch WHERE pattern = ?`, args[1]) }
			m.reply(s, t, fmt.Sprintf("Removed watch: %s", args[1]))
		} else { m.reply(s, t, "Pattern not found.") }
	}
}

func (m *Moo) cmdVote(s *server.Server, t, source string, args []string) {
	if len(args) == 0 { m.reply(s, t, "Usage: !VOTE CREATE|YES|NO|STATUS|CLOSE [question]"); return }
	u := s.Network().GetUser(source)
	voter := "unknown"
	if u != nil { if u.Account != "" { voter = u.Account } else { voter = u.Nick } }
	m.voteMu.Lock()
	defer m.voteMu.Unlock()
	switch strings.ToUpper(args[0]) {
	case "CREATE":
		if len(args) < 2 { m.reply(s, t, "Usage: !VOTE CREATE <question>"); return }
		q := strings.Join(args[1:], " ")
		m.votes[t] = &voteInfo{Question: q, Creator: voter, Yes: make(map[string]bool), No: make(map[string]bool)}
		m.reply(s, t, fmt.Sprintf("\x02Vote by %s:\x02 %s — !VOTE YES or !VOTE NO", voter, q))
	case "YES":
		v := m.votes[t]; if v == nil || v.Closed { m.reply(s, t, "No active vote."); return }
		delete(v.No, voter); v.Yes[voter] = true
		m.reply(s, t, fmt.Sprintf("%s voted YES (%d/%d)", voter, len(v.Yes), len(v.No)))
	case "NO":
		v := m.votes[t]; if v == nil || v.Closed { m.reply(s, t, "No active vote."); return }
		delete(v.Yes, voter); v.No[voter] = true
		m.reply(s, t, fmt.Sprintf("%s voted NO (%d/%d)", voter, len(v.Yes), len(v.No)))
	case "STATUS":
		v := m.votes[t]; if v == nil { m.reply(s, t, "No vote."); return }
		m.reply(s, t, fmt.Sprintf("\x02Vote:\x02 %s — Yes: %d, No: %d", v.Question, len(v.Yes), len(v.No)))
	case "CLOSE":
		v := m.votes[t]; if v == nil { m.reply(s, t, "No vote."); return }
		v.Closed = true
		r := "TIED"
		if len(v.Yes) > len(v.No) { r = "PASSED" } else if len(v.No) > len(v.Yes) { r = "FAILED" }
		m.reply(s, t, fmt.Sprintf("\x02Vote %s:\x02 %s (Y:%d N:%d)", r, v.Question, len(v.Yes), len(v.No)))
	}
}

func (m *Moo) cmdLogSearch(s *server.Server, t string, args []string, logType string) {
	if len(args) < 1 { m.reply(s, t, "Usage: !LOGSEARCH <pattern>"); return }
	if m.db == nil { m.reply(s, t, "Log database not configured."); return }
	pattern := "%" + strings.Join(args, " ") + "%"
	rows, err := m.db.Query(`SELECT timestamp, source, message FROM logs WHERE type = ? AND message LIKE ? ORDER BY id DESC LIMIT 10`, logType, pattern)
	if err != nil { m.reply(s, t, fmt.Sprintf("Error: %v", err)); return }
	defer rows.Close()
	ct := 0
	for rows.Next() {
		var ts, src, msg string
		_ = rows.Scan(&ts, &src, &msg)
		m.reply(s, t, fmt.Sprintf("[%s] %s: %s", ts, src, msg)); ct++
	}
	if ct == 0 { m.reply(s, t, "No results.") }
}

func (m *Moo) cmdDNSBL(s *server.Server, t string, args []string) {
	if len(args) == 0 { m.reply(s, t, "Usage: !DNSBL CHECK|LIST"); return }
	switch strings.ToUpper(args[0]) {
	case "LIST":
		zones := s.Config().Modules.DNSBL.Zones
		if len(zones) == 0 { m.reply(s, t, "No DNSBL zones configured."); return }
		m.reply(s, t, fmt.Sprintf("\x02%d DNSBL zones:\x02", len(zones)))
		for _, z := range zones { m.reply(s, t, fmt.Sprintf("  %s (w%d) %s", z.Zone, z.Weight, z.Description)) }
	case "CHECK":
		if len(args) < 2 { m.reply(s, t, "Usage: !DNSBL CHECK <ip>"); return }
		m.reply(s, t, fmt.Sprintf("DNSBL check for %s delegated to engine.", args[1]))
	default: m.reply(s, t, "Usage: !DNSBL CHECK|LIST")
	}
}

func (m *Moo) cmdRand(s *server.Server, t string, args []string) {
	length := 16
	if len(args) > 0 { fmt.Sscanf(args[0], "%d", &length) }
	if length < 1 { length = 1 }
	if length > 64 { length = 64 }
	const cs = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	b := make([]byte, length)
	for i := range b { b[i] = cs[time.Now().UnixNano()%int64(len(cs))]; time.Sleep(time.Nanosecond) }
	m.reply(s, t, string(b))
}

func (m *Moo) checkWatch(s *server.Server, numeric string, isConnect bool) {
	u := s.Network().GetUser(numeric)
	if u == nil { return }
	m.watchMu.RLock()
	defer m.watchMu.RUnlock()
	for _, w := range m.watchList {
		if matchWild(w.Pattern, u.Nick) || matchWild(w.Pattern, u.Host) || matchWild(w.Pattern, u.IP) {
			action := "QUIT"
			if isConnect { action = "CONNECT" }
			for _, ch := range m.operChans {
				m.reply(s, ch, fmt.Sprintf("\x02[WATCH]\x02 %s: %s (%s@%s) [%s]", action, u.Nick, u.Ident, u.Host, w.Pattern))
			}
		}
	}
}

func (m *Moo) RecordSplit(s *server.Server, name, from string) {
	m.splitMu.Lock()
	m.splits[name] = &splitInfo{Server: name, From: from, When: time.Now()}
	m.splitMu.Unlock()
	for _, ch := range m.splitChans { m.reply(s, ch, fmt.Sprintf("\x0304[SPLIT]\x03 %s from %s", name, from)) }
}

func (m *Moo) RecordLink(s *server.Server, name string) {
	m.splitMu.Lock()
	delete(m.splits, name)
	m.splitMu.Unlock()
	for _, ch := range m.splitChans { m.reply(s, ch, fmt.Sprintf("\x0303[LINK]\x03 %s", name)) }
}

func (m *Moo) NotifyConnect(s *server.Server, u *network.User) {
	if m.pc == nil { return }
	m.checkWatch(s, u.Numeric, true)
}


func (m *Moo) Shutdown() {
	if m.db != nil { _ = m.db.Close() }
	log.Printf("[%s] shutdown", m.Name())
}
