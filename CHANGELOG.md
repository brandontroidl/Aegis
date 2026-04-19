# Aegis Changelog

## 1.1.0 (2026-04-19) — Four additional Rizon moo plugins ported

Extends the Aegis module set with the four highest-value Rizon `moo` plugins that hadn't been ported in Brandon's original acid port. Total modules now 13 (was 9). All four are disabled by default; enable via their `[modules.*]` TOML stanzas.

### Added

- **`modules/watch.go`** — User/host watchlist with alerts. Ported from Rizon moo's `watch/` plugin. Opers PM the `Watch` bot to `ADD <mask> <reason>`, `DEL <id|mask>`, `LIST`, or `CHECK <mask>`. SQLite-backed persistence at `data/watch.db` (table: `watch_entries`). When a user whose `nick!user@host` matches any entry connects or changes nick, Aegis posts an alert to the configured `alert_channel`.
- **`modules/vote.go`** — Channel polling service. Ported from Rizon moo's `vote/` plugin. Channel ops run `.vote <question>` to start a poll; anyone in the channel casts `.yes` / `.no` / `.abstain`. A reaper goroutine ticks every 30 seconds and announces results when a poll's `default_minutes` duration elapses. Ops can force `.endvote` early or query `.votestatus` for running tallies.
- **`modules/tickets.go`** — Support ticket system. Ported from Rizon moo's `tickets/` plugin. Users PM `/msg Tickets OPEN <subject>` to file a help request; opers see the queue with `LIST`, claim with `TAKE`, add `NOTE`s, and `CLOSE` when resolved. SQLite-backed at `data/tickets.db` (table: `tickets` with state: open/taken/closed). New tickets post a channel alert to `alert_channel`.
- **`modules/wiki.go`** — Wikipedia/MediaWiki lookup. Ported from Rizon moo's `wiki/` plugin. In-channel `.wiki <topic>` or `/msg Wiki <topic>` queries the configured MediaWiki API endpoint (default `en.wikipedia.org`) via `action=query&prop=extracts&exintro=1` and posts the intro snippet plus canonical URL. `endpoint` and `site_url` are configurable so it also works against MediaWikis on other language editions or self-hosted wikis.

### Config changes

- New types in `config/config.go`: `TicketsConfig`, `VoteConfig`, `WikiConfig`. `WatchConfig` already existed from 1.0.0.
- `ModulesConfig` fields added: `Tickets`, `Vote`, `Wiki` (Watch already present).
- `aegis.toml.example` updated with `[modules.vote]`, `[modules.tickets]`, `[modules.wiki]` stanzas. The `[modules.watch]` stanza from 1.0.0 is unchanged.

### Rizon moo plugins deliberately not ported

These remain unported in Aegis 1.1.0 and were evaluated case-by-case:

- **`servermonitor`** (1,136 LOC) — uptime / lag / TLS cert / DNS / split monitoring. High value but large surface that deserves a dedicated session; next milestone candidate.
- **`commands`** (640 LOC) — staff command library that overlaps substantially with Moo's existing command table.
- **`commits`** (412 LOC) and **`grafana`** (279 LOC) — both covered by Aegis's existing `webhooks.go`.
- **`random`** (1,261 LOC) — generic miscellany; Rizon-specific, low reusability.
- **`dnsblstats`** (557 LOC) — metrics-only companion to `dnsbl`, nice-to-have.
- **`fun`** (311 LOC) — staff-channel fun commands; partially duplicated by Noesis's `internets` and `gameserv`.
- **`test`** — testing scaffolding, not needed in a production tree.

## 1.0.0 (2026-04-19) — Forked from acid 1.9.0's abuse/monitoring layer

First release. Aegis is the abuse-detection, monitoring, and integration half of what used to be a single `acid` services daemon. The other half — framework, fun bots, Rizon-acid-lineage modules — is now the separate Noesis project. Aegis depends on Noesis as a Go module.

### Modules (from Rizon moo lineage)
- `modules/moo.go` — central oper-channel broker with flood/join-rate/kline alerts
- `modules/dnsbl.go` — multi-zone DNSBL with weighted scoring and gline integration
- `modules/mxbl.go` — MX domain blacklist for registration email validation
- `modules/proxyscan.go` — SOCKS4/5/HTTP proxy scanner on connect
- `modules/osflood.go` — SNO_OPS oper-notice flood detector
- `modules/antiidle.go` — idle-kick enforcement in oper channels
- `modules/track.go` — per-channel activity audit trail
- `modules/webhooks.go` — GitLab and Grafana webhook ingest to IRC
- `modules/chanlog.go` — structured channel logging

All nine inherit directly from `acid 1.9.0`'s `mod_*` files. The only substantive changes in the port:

### Changes from acid
- **Type names dropped `Mod` prefix** (`ModAntiIdle` → `AntiIdle`, `ModDNSBL` → `DNSBL`, etc.) — they're first-class modules here, not modifiers of another module.
- **Constructors take typed configs** — `NewAntiIdle(cfg config.AntiIdleConfig)` rather than fetching from `s.Config().Modules.AntiIdle`. This is necessary because Aegis's modules receive an `s *noesis.Server` whose config is `*noesis.Config`, which doesn't contain the Aegis-specific module config fields. Aegis's own `config/config.go` owns those.
- **`Moo` no longer holds SetMoo on Sentinel** — Sentinel is a Noesis module and no longer has that dependency.
- **`matchWild` moved to `modules/util.go`** — was in `moo.go`, shared across modules.

### Added
- `config/config.go` — Aegis-native config with its own `Config` type and `ModulesConfig`. Re-uses Noesis's core config structs (`ServerConfig`, `UplinkConfig`, `ServicesConfig`, `IRCv3Config`) via import so the P10 link, flood control, and IRCv3 settings have identical semantics.
- `main.go` — Aegis's own `main` that loads its config, calls `noesis/server.New(cfg.AsNoesis())`, and registers Aegis modules with their typed configs. No reuse of Noesis's `modules.RegisterAll()`.
- `aegis.toml.example` — sample config.
- `go.mod` — declares Aegis as module `github.com/brandontroidl/aegis` with local `replace` directive pointing at `../Noesis` for development. Remove the `replace` line once Noesis is published to a module proxy.

### How to deploy alongside Noesis

Aegis is a **second services daemon** with its own P10 numeric. Configure a separate `Connect` block for it in Cathexis's `ircd.conf`, assign it a different numeric from Noesis, and give both daemons their own HMAC link passwords. Both run simultaneously on the same network.
