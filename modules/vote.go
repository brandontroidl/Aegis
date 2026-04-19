// Copyright (c) Cathexis Development (Aegis)
// SPDX-License-Identifier: GPL-2.0-only
//
// modules/vote.go — Channel vote / polling service.
//
// Ported from Rizon moo's vote/ plugin. Channel ops/halfops can start a
// vote, other users in the channel cast yes/no/abstain. Results are
// announced when the vote duration expires.

package modules

import (
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/brandontroidl/aegis/config"
	"github.com/brandontroidl/noesis/ircv3"
	"github.com/brandontroidl/noesis/server"
)

type ongoingVote struct {
	Channel   string
	Question  string
	StartedBy string
	StartedAt time.Time
	EndsAt    time.Time
	Ballots   map[string]string // voter account -> "yes"/"no"/"abstain"
}

type Vote struct {
	storedCfg config.VoteConfig
	pc        *server.PseudoClient

	mu    sync.Mutex
	polls map[string]*ongoingVote // channel -> poll
}

func NewVote(cfg config.VoteConfig) *Vote {
	return &Vote{storedCfg: cfg, polls: make(map[string]*ongoingVote)}
}
func (v *Vote) Name() string { return "vote" }

func (v *Vote) Init(s *server.Server) error {
	cfg := v.storedCfg
	if !cfg.Enabled {
		log.Printf("[%s] disabled", v.Name())
		return nil
	}
	pc, err := s.IntroducePseudoClient("Vote", "vote", s.Config().Server.Name, "Channel Polling Service", v)
	if err != nil {
		return fmt.Errorf("introduce Vote: %w", err)
	}
	v.pc = pc
	go v.reaper(s)
	log.Printf("[%s] initialized", v.Name())
	return nil
}

func (v *Vote) HandleMessage(s *server.Server, msg *ircv3.P10Message) {
	if v.pc == nil || (msg.Command != "P" && msg.Command != "PRIVMSG") || len(msg.Params) < 2 {
		return
	}
	target := msg.Params[0]
	text := msg.Params[1]

	isDirect := strings.EqualFold(target, v.pc.Nick) || strings.EqualFold(target, v.pc.Numeric)
	isChan := strings.HasPrefix(target, "#") || strings.HasPrefix(target, "&")

	if !isDirect && !isChan {
		return
	}
	if isChan && !strings.HasPrefix(text, ".") {
		return
	}
	cmdText := strings.TrimPrefix(text, ".")
	parts := strings.Fields(cmdText)
	if len(parts) == 0 {
		return
	}
	cmd := strings.ToLower(parts[0])
	args := parts[1:]

	switch cmd {
	case "vote", "startvote":
		v.cmdStart(s, msg, target, args)
	case "yes", "y":
		v.cast(s, msg, target, "yes")
	case "no", "n":
		v.cast(s, msg, target, "no")
	case "abstain", "abs":
		v.cast(s, msg, target, "abstain")
	case "votestatus", "voteinfo":
		v.cmdStatus(s, msg, target)
	case "endvote":
		v.cmdEnd(s, msg, target)
	}
}

func (v *Vote) cmdStart(s *server.Server, msg *ircv3.P10Message, target string, args []string) {
	if !strings.HasPrefix(target, "#") {
		_ = s.SendNotice(v.pc.Numeric, msg.Source, "Vote must be started in a channel.")
		return
	}
	if !v.isChannelOp(s, msg.Source, target) {
		_ = s.SendNotice(v.pc.Numeric, msg.Source, "Only channel ops can start a vote.")
		return
	}
	if len(args) == 0 {
		_ = s.SendNotice(v.pc.Numeric, msg.Source, "Usage: .vote <question>")
		return
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if _, ok := v.polls[target]; ok {
		_ = s.SendNotice(v.pc.Numeric, msg.Source, "A vote is already in progress here.")
		return
	}
	if v.storedCfg.MaxConcurrent > 0 && len(v.polls) >= v.storedCfg.MaxConcurrent {
		_ = s.SendNotice(v.pc.Numeric, msg.Source, "Too many concurrent votes network-wide.")
		return
	}
	dur := time.Duration(v.storedCfg.DefaultMinutes) * time.Minute
	if dur == 0 {
		dur = 5 * time.Minute
	}
	u := s.Network().GetUser(msg.Source)
	who := "someone"
	if u != nil {
		who = u.Nick
	}
	poll := &ongoingVote{
		Channel:   target,
		Question:  strings.Join(args, " "),
		StartedBy: who,
		StartedAt: time.Now(),
		EndsAt:    time.Now().Add(dur),
		Ballots:   make(map[string]string),
	}
	v.polls[target] = poll
	_ = s.SendPrivmsg(v.pc.Numeric, target,
		fmt.Sprintf("\x02[VOTE]\x02 %s started: \x02%s\x02 — cast with .yes / .no / .abstain (ends in %v)",
			who, poll.Question, dur.Round(time.Second)))
}

func (v *Vote) cast(s *server.Server, msg *ircv3.P10Message, target, ballot string) {
	if !strings.HasPrefix(target, "#") {
		return
	}
	u := s.Network().GetUser(msg.Source)
	if u == nil {
		return
	}
	voter := u.Nick
	if u.Account != "" {
		voter = u.Account
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	poll, ok := v.polls[target]
	if !ok {
		return
	}
	prev := poll.Ballots[voter]
	poll.Ballots[voter] = ballot
	if prev == "" {
		_ = s.SendNotice(v.pc.Numeric, msg.Source, fmt.Sprintf("Counted your vote: %s", ballot))
	} else if prev != ballot {
		_ = s.SendNotice(v.pc.Numeric, msg.Source, fmt.Sprintf("Updated your vote from %s to %s", prev, ballot))
	}
}

func (v *Vote) cmdStatus(s *server.Server, msg *ircv3.P10Message, target string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	poll, ok := v.polls[target]
	if !ok {
		_ = s.SendNotice(v.pc.Numeric, msg.Source, "No active vote here.")
		return
	}
	yes, no, abs := tallyVotes(poll)
	_ = s.SendPrivmsg(v.pc.Numeric, target,
		fmt.Sprintf("\x02[VOTE]\x02 %s — yes: %d, no: %d, abstain: %d — ends %v",
			poll.Question, yes, no, abs, poll.EndsAt.Sub(time.Now()).Round(time.Second)))
}

func (v *Vote) cmdEnd(s *server.Server, msg *ircv3.P10Message, target string) {
	if !v.isChannelOp(s, msg.Source, target) {
		_ = s.SendNotice(v.pc.Numeric, msg.Source, "Only channel ops can end a vote early.")
		return
	}
	v.mu.Lock()
	poll, ok := v.polls[target]
	if ok {
		delete(v.polls, target)
	}
	v.mu.Unlock()
	if !ok {
		_ = s.SendNotice(v.pc.Numeric, msg.Source, "No active vote here.")
		return
	}
	v.announceResult(s, poll)
}

func (v *Vote) reaper(s *server.Server) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for range ticker.C {
		now := time.Now()
		var expired []*ongoingVote
		v.mu.Lock()
		for ch, p := range v.polls {
			if now.After(p.EndsAt) {
				expired = append(expired, p)
				delete(v.polls, ch)
			}
		}
		v.mu.Unlock()
		for _, p := range expired {
			v.announceResult(s, p)
		}
	}
}

func (v *Vote) announceResult(s *server.Server, p *ongoingVote) {
	yes, no, abs := tallyVotes(p)
	result := "tied"
	switch {
	case yes > no:
		result = "\x02PASSED\x02"
	case no > yes:
		result = "\x02FAILED\x02"
	}
	_ = s.SendPrivmsg(v.pc.Numeric, p.Channel,
		fmt.Sprintf("\x02[VOTE CLOSED]\x02 %s — %s (yes: %d, no: %d, abstain: %d)",
			p.Question, result, yes, no, abs))
}

func tallyVotes(p *ongoingVote) (yes, no, abs int) {
	for _, b := range p.Ballots {
		switch b {
		case "yes":
			yes++
		case "no":
			no++
		case "abstain":
			abs++
		}
	}
	return
}

// isChannelOp checks whether the user has +o, +h, or founder status in channel.
func (v *Vote) isChannelOp(s *server.Server, numeric, channel string) bool {
	u := s.Network().GetUser(numeric)
	if u == nil {
		return false
	}
	if u.IsOper() {
		return true
	}
	modes, ok := u.Channels[strings.ToLower(channel)]
	if !ok {
		return false
	}
	return strings.ContainsAny(modes, "oh")
}

func (v *Vote) Shutdown() {}
