// Copyright (c) Cathexis Development (Aegis)
// SPDX-License-Identifier: GPL-2.0-only
//
// modules/mod_track.go — User event tracking to channel. Based on x3 mod-track.

package modules

import (
	"fmt"
	"log"

	"github.com/brandontroidl/aegis/config"
	"github.com/brandontroidl/noesis/ircv3"
	"github.com/brandontroidl/noesis/server"
)

type Track struct {
	storedCfg config.TrackConfig
	enabled   bool
	channel   string
	trackNick bool
	trackJoin bool
	trackPart bool
	trackKick bool
	trackNew  bool
	trackQuit bool
	trackAuth bool
	moo       *Moo
}

func NewTrack(cfg config.TrackConfig) *Track { return &Track{storedCfg: cfg} }
func (t *Track) Name() string { return "mod_track" }
func (t *Track) SetMoo(m *Moo) { t.moo = m }

func (t *Track) Init(s *server.Server) error {
	cfg := t.storedCfg
	if !cfg.Enabled { log.Printf("[%s] disabled", t.Name()); return nil }
	t.enabled = true; t.channel = cfg.Channel
	t.trackNick = cfg.TrackNick; t.trackJoin = cfg.TrackJoin; t.trackPart = cfg.TrackPart
	t.trackKick = cfg.TrackKick; t.trackNew = cfg.TrackNew; t.trackQuit = cfg.TrackQuit; t.trackAuth = cfg.TrackAuth
	log.Printf("[%s] initialized channel=%s", t.Name(), t.channel)
	return nil
}

func (t *Track) send(s *server.Server, msg string) {
	if t.moo != nil && t.moo.pc != nil && t.channel != "" { _ = s.SendPrivmsg(t.moo.pc.Numeric, t.channel, msg) }
}

func (t *Track) RegisterHooks(hm *server.HookManager) {
	hm.Register(server.EventNick, func(s *server.Server, msg *ircv3.P10Message) {
		if !t.enabled || !t.trackNew { return }
		u := s.Network().GetUser(msg.Source); if u == nil { return }
		t.send(s, fmt.Sprintf("[NEW] %s (%s@%s) [%s] on %s", u.Nick, u.Ident, u.Host, u.Gecos, u.Server))
	})
	hm.Register(server.EventJoin, func(s *server.Server, msg *ircv3.P10Message) {
		if !t.enabled || !t.trackJoin { return }
		u := s.Network().GetUser(msg.Source); if u == nil { return }
		ch := ""; if len(msg.Params) > 0 { ch = msg.Params[0] }
		t.send(s, fmt.Sprintf("[JOIN] %s -> %s", u.Nick, ch))
	})
	hm.Register(server.EventPart, func(s *server.Server, msg *ircv3.P10Message) {
		if !t.enabled || !t.trackPart { return }
		u := s.Network().GetUser(msg.Source); if u == nil { return }
		ch := ""; if len(msg.Params) > 0 { ch = msg.Params[0] }
		t.send(s, fmt.Sprintf("[PART] %s <- %s", u.Nick, ch))
	})
	hm.Register(server.EventQuit, func(s *server.Server, msg *ircv3.P10Message) {
		if !t.enabled || !t.trackQuit { return }
		u := s.Network().GetUser(msg.Source); nick := msg.Source; if u != nil { nick = u.Nick }
		reason := ""; if len(msg.Params) > 0 { reason = msg.Params[0] }
		t.send(s, fmt.Sprintf("[QUIT] %s (%s)", nick, reason))
	})
	hm.Register(server.EventKick, func(s *server.Server, msg *ircv3.P10Message) {
		if !t.enabled || !t.trackKick { return }
		ch := ""; tgt := ""; reason := ""
		if len(msg.Params) > 0 { ch = msg.Params[0] }
		if len(msg.Params) > 1 { tgt = msg.Params[1] }
		if len(msg.Params) > 2 { reason = msg.Params[2] }
		u := s.Network().GetUser(tgt); if u != nil { tgt = u.Nick }
		t.send(s, fmt.Sprintf("[KICK] %s from %s (%s)", tgt, ch, reason))
	})
	hm.Register(server.EventAccount, func(s *server.Server, msg *ircv3.P10Message) {
		if !t.enabled || !t.trackAuth { return }
		u := s.Network().GetUser(msg.Source); if u == nil { return }
		t.send(s, fmt.Sprintf("[AUTH] %s -> %s", u.Nick, u.Account))
	})
}

func (t *Track) HandleMessage(s *server.Server, msg *ircv3.P10Message) {}
func (t *Track) Shutdown() { log.Printf("[%s] shutdown", t.Name()) }
