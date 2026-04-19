// Copyright (c) Cathexis Development (Aegis)
// SPDX-License-Identifier: GPL-2.0-only
//
// modules/mod_chanlog.go — Channel activity logger for IRC statistics.
// Writes logs in eggdrop format for pisg (Perl IRC Statistics Generator).
//
// Log format (eggdrop):
//   [HH:MM] <nick> message
//   [HH:MM] Action: nick does something
//   [HH:MM] nick joined #channel.
//   [HH:MM] nick left #channel (reason).
//   [HH:MM] nick kicked from #channel by kicker: reason
//   [HH:MM] nick changed nick to newnick.
//   [HH:MM] Topic changed on #channel by nick: new topic
//   [HH:MM] #channel: mode change '+o nick' by setter

package modules

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/brandontroidl/aegis/config"
	"github.com/brandontroidl/noesis/ircv3"
	"github.com/brandontroidl/noesis/server"
)

type ChanLog struct {
	storedCfg config.ChanLogConfig
	enabled  bool
	logDir   string
	channels map[string]bool
	mu       sync.Mutex
	files    map[string]*os.File
	lastDate map[string]string
}

func NewChanLog(cfg config.ChanLogConfig) *ChanLog { return &ChanLog{storedCfg: cfg} }
func (cl *ChanLog) Name() string { return "mod_chanlog" }

func (cl *ChanLog) Init(s *server.Server) error {
	cfg := cl.storedCfg
	if !cfg.Enabled {
		log.Printf("[%s] disabled", cl.Name())
		return nil
	}

	cl.enabled = true
	cl.logDir = cfg.LogDir
	cl.channels = make(map[string]bool)
	cl.files = make(map[string]*os.File)
	cl.lastDate = make(map[string]string)

	for _, ch := range cfg.Channels {
		cl.channels[strings.ToLower(ch)] = true
	}

	// Create log directory
	if err := os.MkdirAll(cl.logDir, 0755); err != nil {
		return fmt.Errorf("chanlog: cannot create log dir %s: %v", cl.logDir, err)
	}

	log.Printf("[%s] initialized logdir=%s channels=%d", cl.Name(), cl.logDir, len(cl.channels))
	return nil
}

func (cl *ChanLog) HandleMessage(s *server.Server, msg *ircv3.P10Message) {}

func (cl *ChanLog) Shutdown() {
	cl.mu.Lock()
	defer cl.mu.Unlock()
	for _, f := range cl.files {
		f.Close()
	}
	cl.files = nil
	log.Printf("[%s] shutdown", cl.Name())
}

func (cl *ChanLog) RegisterHooks(hm *server.HookManager) {
	hm.Register(server.EventMessage, func(s *server.Server, msg *ircv3.P10Message) {
		if !cl.enabled || len(msg.Params) < 2 {
			return
		}
		target := strings.ToLower(msg.Param(0))
		if !cl.channels[target] {
			return
		}
		u := s.Network().GetUser(msg.Source)
		if u == nil {
			return
		}
		text := msg.Trailing()
		now := time.Now()

		// Check for ACTION
		if strings.HasPrefix(text, "\x01ACTION ") && strings.HasSuffix(text, "\x01") {
			action := text[8 : len(text)-1]
			cl.writeLine(target, now, fmt.Sprintf("Action: %s %s", u.Nick, action))
		} else {
			cl.writeLine(target, now, fmt.Sprintf("<%s> %s", u.Nick, text))
		}
	})

	hm.Register(server.EventJoin, func(s *server.Server, msg *ircv3.P10Message) {
		if !cl.enabled {
			return
		}
		u := s.Network().GetUser(msg.Source)
		if u == nil {
			return
		}
		ch := ""
		if len(msg.Params) > 0 {
			ch = msg.Params[0]
		}
		if !cl.channels[strings.ToLower(ch)] {
			return
		}
		cl.writeLine(strings.ToLower(ch), time.Now(),
			fmt.Sprintf("%s (%s@%s) joined %s.", u.Nick, u.Ident, u.Host, ch))
	})

	hm.Register(server.EventPart, func(s *server.Server, msg *ircv3.P10Message) {
		if !cl.enabled {
			return
		}
		u := s.Network().GetUser(msg.Source)
		if u == nil {
			return
		}
		ch := ""
		if len(msg.Params) > 0 {
			ch = msg.Params[0]
		}
		if !cl.channels[strings.ToLower(ch)] {
			return
		}
		reason := msg.Trailing()
		cl.writeLine(strings.ToLower(ch), time.Now(),
			fmt.Sprintf("%s (%s@%s) left %s (%s).", u.Nick, u.Ident, u.Host, ch, reason))
	})

	hm.Register(server.EventQuit, func(s *server.Server, msg *ircv3.P10Message) {
		if !cl.enabled {
			return
		}
		u := s.Network().GetUser(msg.Source)
		if u == nil {
			return
		}
		reason := msg.Trailing()
		// Log quit in all tracked channels the user was in
		for chName := range u.Channels {
			if cl.channels[strings.ToLower(chName)] {
				cl.writeLine(strings.ToLower(chName), time.Now(),
					fmt.Sprintf("%s (%s@%s) left irc: %s", u.Nick, u.Ident, u.Host, reason))
			}
		}
	})

	hm.Register(server.EventKick, func(s *server.Server, msg *ircv3.P10Message) {
		if !cl.enabled || len(msg.Params) < 2 {
			return
		}
		ch := msg.Param(0)
		if !cl.channels[strings.ToLower(ch)] {
			return
		}
		kicked := msg.Param(1)
		kicker := ""
		if u := s.Network().GetUser(msg.Source); u != nil {
			kicker = u.Nick
		}
		reason := msg.Trailing()
		cl.writeLine(strings.ToLower(ch), time.Now(),
			fmt.Sprintf("%s kicked from %s by %s: %s", kicked, ch, kicker, reason))
	})

	hm.Register(server.EventNick, func(s *server.Server, msg *ircv3.P10Message) {
		if !cl.enabled || len(msg.Params) < 1 {
			return
		}
		u := s.Network().GetUser(msg.Source)
		if u == nil {
			return
		}
		newNick := msg.Param(0)
		for chName := range u.Channels {
			if cl.channels[strings.ToLower(chName)] {
				cl.writeLine(strings.ToLower(chName), time.Now(),
					fmt.Sprintf("%s is now known as %s.", u.Nick, newNick))
			}
		}
	})

	hm.Register(server.EventTopic, func(s *server.Server, msg *ircv3.P10Message) {
		if !cl.enabled || len(msg.Params) < 1 {
			return
		}
		ch := msg.Param(0)
		if !cl.channels[strings.ToLower(ch)] {
			return
		}
		setter := msg.Source
		if u := s.Network().GetUser(msg.Source); u != nil {
			setter = u.Nick
		}
		topic := msg.Trailing()
		cl.writeLine(strings.ToLower(ch), time.Now(),
			fmt.Sprintf("Topic changed on %s by %s: %s", ch, setter, topic))
	})

	hm.Register(server.EventMode, func(s *server.Server, msg *ircv3.P10Message) {
		if !cl.enabled || len(msg.Params) < 2 {
			return
		}
		ch := msg.Param(0)
		if !cl.channels[strings.ToLower(ch)] {
			return
		}
		setter := msg.Source
		if u := s.Network().GetUser(msg.Source); u != nil {
			setter = u.Nick
		}
		modes := strings.Join(msg.Params[1:], " ")
		cl.writeLine(strings.ToLower(ch), time.Now(),
			fmt.Sprintf("%s: mode change '%s' by %s", ch, modes, setter))
	})
}

func (cl *ChanLog) writeLine(channel string, t time.Time, line string) {
	cl.mu.Lock()
	defer cl.mu.Unlock()

	dateStr := t.Format("2006-01-02")
	timeStr := t.Format("15:04")

	// Rotate log file daily
	key := channel
	if cl.lastDate[key] != dateStr {
		if f, ok := cl.files[key]; ok {
			f.Close()
			delete(cl.files, key)
		}
		cl.lastDate[key] = dateStr
	}

	// Open/create log file
	f, ok := cl.files[key]
	if !ok {
		// Filename: #channel.YYYY-MM-DD.log
		safeName := strings.TrimLeft(channel, "#&+!")
		filename := filepath.Join(cl.logDir, fmt.Sprintf("%s.%s.log", safeName, dateStr))
		var err error
		f, err = os.OpenFile(filename, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
		if err != nil {
			log.Printf("[mod_chanlog] error opening %s: %v", filename, err)
			return
		}
		cl.files[key] = f
	}

	fmt.Fprintf(f, "[%s] %s\n", timeStr, line)
}
