// Copyright (c) Cathexis Development (Aegis)
// SPDX-License-Identifier: GPL-2.0-only
//
// aegis — Abuse detection and network monitoring services for Cathexis IRCd.
//
// Aegis is a consumer of the Noesis framework. It connects to Cathexis over
// P10 (via Noesis's server package) and registers its own pseudo-clients for
// flood/clone detection, DNSBL enforcement, mail blacklists, proxy scanning,
// channel activity tracking, webhook ingest, and channel logging.
//
// The shield half of the Cathexis stack (Athena's aegis / Ἀθηνᾶ's αἰγίς):
//   - Cathexis IRCd     — the protocol core
//   - Synaxis services  — the conventional services (NickServ/ChanServ/etc.)
//   - Noesis framework  — the services framework + Rizon-equivalent bots
//   - Aegis             — THIS: abuse detection and monitoring
//   - Lexis webchat     — IRCv3 Web client
//   - Cerberus DNSBL    — external reputation server

package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/brandontroidl/aegis/config"
	"github.com/brandontroidl/aegis/modules"
	"github.com/brandontroidl/noesis/server"
)

const (
	Version   = "1.1.0"
	BuildName = "aegis"
)

func main() {
	configPath := flag.String("config", "aegis.toml", "Path to configuration file")
	showVersion := flag.Bool("version", false, "Show version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Printf("%s version %s\n", BuildName, Version)
		os.Exit(0)
	}

	log.SetFlags(log.LstdFlags | log.Lmicroseconds)
	log.Printf("%s v%s starting (Noesis framework consumer)", BuildName, Version)

	// Load Aegis-native TOML config
	cfg, err := config.Load(*configPath)
	if err != nil {
		log.Fatalf("Failed to load config %s: %v", *configPath, err)
	}
	log.Printf("Configuration loaded from %s", *configPath)

	// Construct the Noesis server from Aegis's core-config fields.
	// Modules are registered manually below, so we skip noesis/modules.RegisterAll().
	srv, err := server.New(cfg.AsNoesis())
	if err != nil {
		log.Fatalf("Failed to create server: %v", err)
	}

	// Register Aegis modules with their typed configs.
	// Order matters here: Moo is the central oper-channel broker so we set
	// it up first and then hand it to subscribers that want to emit alerts.
	moo := modules.NewMoo(cfg.Modules.Moo)
	dnsbl := modules.NewDNSBL(cfg.Modules.DNSBL)
	proxyscan := modules.NewProxyScan(cfg.Modules.ProxyScan)
	mxbl := modules.NewMXBL(cfg.Modules.MXBL)
	track := modules.NewTrack(cfg.Modules.Track)
	webhooks := modules.NewWebhooks(cfg.Modules.Webhooks)
	osflood := modules.NewOSFlood(cfg.Modules.OSFlood)
	antiidle := modules.NewAntiIdle(cfg.Modules.AntiIdle)
	chanlog := modules.NewChanLog(cfg.Modules.ChanLog)
	watch := modules.NewWatch(cfg.Modules.Watch)
	vote := modules.NewVote(cfg.Modules.Vote)
	tickets := modules.NewTickets(cfg.Modules.Tickets)
	wiki := modules.NewWiki(cfg.Modules.Wiki)

	// Wire the Moo alert sink into subscribers that want it.
	dnsbl.SetMoo(moo)
	proxyscan.SetMoo(moo)
	mxbl.SetMoo(moo)
	track.SetMoo(moo)
	webhooks.SetMoo(moo)
	osflood.SetMoo(moo)
	antiidle.SetMoo(moo)

	mods := []server.Module{
		moo,
		dnsbl,
		proxyscan,
		mxbl,
		track,
		webhooks,
		osflood,
		antiidle,
		chanlog,
		watch,
		vote,
		tickets,
		wiki,
	}
	for _, m := range mods {
		srv.RegisterModule(m)
	}
	log.Printf("Registered %d Aegis modules", len(mods))

	// Clean-shutdown signal handling.
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		sig := <-sigChan
		log.Printf("Received signal %s, shutting down", sig)
		srv.Shutdown()
	}()

	srv.RunWithReconnect()
	log.Printf("%s shutdown complete", BuildName)
}
