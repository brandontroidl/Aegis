// Copyright (c) Cathexis Development (Aegis)
// SPDX-License-Identifier: GPL-2.0-only
//
// modules/wiki.go — Wiki lookup service.
//
// Ported from Rizon moo's wiki/ plugin. In-channel .wiki <topic> does a
// MediaWiki-compatible search against the configured endpoint and posts
// the opening snippet plus the canonical URL. Defaults to English Wikipedia.

package modules

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/brandontroidl/aegis/config"
	"github.com/brandontroidl/noesis/ircv3"
	"github.com/brandontroidl/noesis/server"
)

type Wiki struct {
	storedCfg config.WikiConfig
	pc        *server.PseudoClient
	http      *http.Client
}

func NewWiki(cfg config.WikiConfig) *Wiki {
	return &Wiki{storedCfg: cfg, http: &http.Client{Timeout: 10 * time.Second}}
}
func (w *Wiki) Name() string { return "wiki" }

func (w *Wiki) Init(s *server.Server) error {
	cfg := w.storedCfg
	if !cfg.Enabled {
		log.Printf("[%s] disabled", w.Name())
		return nil
	}
	nick := cfg.Nick
	if nick == "" {
		nick = "Wiki"
	}
	ident := cfg.Ident
	if ident == "" {
		ident = "wiki"
	}
	gecos := cfg.Gecos
	if gecos == "" {
		gecos = "Wikipedia Lookup"
	}
	if w.storedCfg.Endpoint == "" {
		w.storedCfg.Endpoint = "https://en.wikipedia.org/w/api.php"
	}
	if w.storedCfg.SiteURL == "" {
		w.storedCfg.SiteURL = "https://en.wikipedia.org/wiki/"
	}
	pc, err := s.IntroducePseudoClient(nick, ident, s.Config().Server.Name, gecos, w)
	if err != nil {
		return fmt.Errorf("introduce %s: %w", nick, err)
	}
	w.pc = pc
	log.Printf("[%s] initialized as %s (endpoint=%s)", w.Name(), nick, w.storedCfg.Endpoint)
	return nil
}

func (w *Wiki) HandleMessage(s *server.Server, msg *ircv3.P10Message) {
	if w.pc == nil || (msg.Command != "P" && msg.Command != "PRIVMSG") || len(msg.Params) < 2 {
		return
	}
	target := msg.Params[0]
	text := msg.Params[1]

	isDirect := strings.EqualFold(target, w.pc.Nick) || strings.EqualFold(target, w.pc.Numeric)
	isChan := strings.HasPrefix(target, "#") || strings.HasPrefix(target, "&")

	var cmdText string
	replyTarget := msg.Source

	if isDirect {
		cmdText = text
	} else if isChan {
		if !strings.HasPrefix(text, ".wiki ") && !strings.EqualFold(text, ".wiki") {
			return
		}
		cmdText = strings.TrimPrefix(text, ".wiki")
		replyTarget = target
	} else {
		return
	}
	cmdText = strings.TrimSpace(cmdText)
	// Direct mode expects "wiki <topic>" or just "<topic>"
	cmdText = strings.TrimPrefix(cmdText, "wiki ")
	cmdText = strings.TrimSpace(cmdText)

	if cmdText == "" || strings.EqualFold(cmdText, "help") {
		_ = s.SendNotice(w.pc.Numeric, msg.Source,
			"Usage: .wiki <topic>   (in channel)   or   /msg Wiki <topic>")
		return
	}

	title, extract, ok := w.lookup(cmdText)
	if !ok {
		_ = s.SendPrivmsg(w.pc.Numeric, replyTarget, fmt.Sprintf("No Wikipedia article found for %q.", cmdText))
		return
	}
	if len(extract) > 350 {
		extract = extract[:347] + "..."
	}
	articleURL := w.storedCfg.SiteURL + url.PathEscape(strings.ReplaceAll(title, " ", "_"))
	_ = s.SendPrivmsg(w.pc.Numeric, replyTarget, fmt.Sprintf("\x02%s\x02: %s — %s", title, extract, articleURL))
}

// lookup queries the MediaWiki API for the article summary.
// Uses action=query&prop=extracts with explaintext=1.
func (w *Wiki) lookup(topic string) (title, extract string, ok bool) {
	params := url.Values{}
	params.Set("action", "query")
	params.Set("format", "json")
	params.Set("prop", "extracts")
	params.Set("exintro", "1")
	params.Set("explaintext", "1")
	params.Set("redirects", "1")
	params.Set("titles", topic)

	u := w.storedCfg.Endpoint + "?" + params.Encode()
	resp, err := w.http.Get(u)
	if err != nil {
		return "", "", false
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)

	var result struct {
		Query struct {
			Pages map[string]struct {
				Title   string `json:"title"`
				Extract string `json:"extract"`
				Missing *struct{} `json:"missing"`
			} `json:"pages"`
		} `json:"query"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return "", "", false
	}
	for _, page := range result.Query.Pages {
		if page.Missing != nil {
			return "", "", false
		}
		if page.Extract == "" {
			return page.Title, "(no extract available)", true
		}
		return page.Title, strings.ReplaceAll(page.Extract, "\n", " "), true
	}
	return "", "", false
}

func (w *Wiki) Shutdown() {}
