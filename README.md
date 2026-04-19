# Aegis

**Version 1.0.0** — Abuse detection and network monitoring services for Cathexis IRCd.

From the Greek αἰγίς — the protective shield of Athena (and Zeus before her). Aegis is the shield the network hides behind: DNSBL enforcement, proxy scanning, clone and flood detection, oper-channel monitoring, webhook ingest, channel log mining.

## What Aegis is

Aegis is a **consumer** of the [Noesis](../Noesis) framework. It doesn't implement P10, message-tag handling, or pseudo-client management itself — all of that comes from `github.com/brandontroidl/noesis/server`. Aegis provides the abuse/monitoring layer on top: nine pseudo-client services that speak to operators, scan connecting clients, and wire network events into out-of-band tools like Grafana and GitLab.

| Module | Purpose |
|---|---|
| Moo | Central oper-channel broker (flood alerts, oper notices, kline events) |
| DNSBL | Multi-zone DNSBL lookups with weighted scoring |
| MXBL | Email-domain blacklist for NickServ registration |
| ProxyScan | SOCKS4/5/HTTP proxy detection on connect |
| OSFlood | SNO_OPS flood alerts (when oper-notice volume spikes) |
| AntiIdle | Idle kick enforcement in oper channels |
| Track | Per-channel activity audit trail |
| Webhooks | Inbound GitLab / Grafana webhooks → IRC channel notifications |
| ChanLog | Structured channel logging to disk |

## Build & run

Aegis is developed alongside Noesis in a sibling checkout:

```
~/Noesis/   ← Noesis framework (independent binary)
~/Aegis/    ← this project — imports Noesis via go.mod replace directive
```

```bash
cd ~/Aegis
export GOPROXY=direct GOSUMDB=off  # if behind a proxy allowlist
go build -ldflags="-s -w" -o aegis .
./aegis -config aegis.toml
```

Aegis is a second services daemon alongside Noesis. They run simultaneously, each with its own P10 numeric and `Connect` block in `ircd.conf`. Aegis doesn't talk to Noesis directly — it links to Cathexis and observes the same network events from its own vantage point.

## Depending on Noesis

Aegis's `go.mod`:

```
module github.com/brandontroidl/aegis
go 1.22

require (
    github.com/brandontroidl/noesis v1.0.0
    github.com/BurntSushi/toml v1.6.0
    github.com/mattn/go-sqlite3 v1.14.42
)

replace github.com/brandontroidl/noesis => ../Noesis
```

The `replace` directive points at the local Noesis checkout for development. When Noesis gets published to a Go module proxy, drop that line and Go will resolve the dependency normally.

## What Aegis doesn't do

- Register accounts (that's Synaxis + Cathexis's m_register.c)
- Run trivia, quotes, or fun bots (that's Noesis/FunServ + individual bots)
- Serve DNSBL zones to external clients (that's Cerberus)
- Provide a web UI (Noesis has StatServ for dashboards)

If you find yourself wanting any of those, the home is elsewhere in the stack.

## Related projects

- **Cathexis** — the IRCd
- **Synaxis** — conventional services (NickServ/ChanServ/HostServ/etc.)
- **Noesis** — framework + Rizon-acid-lineage service bots (Aegis's dependency)
- **Lexis** — IRCv3 webchat
- **Cerberus** — DNSBL server

## Lineage

Aegis inherits its modules from Rizon's `moo` Java project (plugins antiidle, commands, commits, dnsbl, grafana, logging, mxbl, osflood, proxyscan, servermonitor, watch, wiki) that Brandon ported to Go inside `acid 1.x` as `mod_*` modules. Splitting them out as Aegis 1.0.0 separates the framework from the abuse layer — you can run Noesis without Aegis if you don't need abuse detection, and you can build your own moo-equivalent against Noesis without forking.
