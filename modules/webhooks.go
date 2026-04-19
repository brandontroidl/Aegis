// Copyright (c) Cathexis Development (Aegis)
// SPDX-License-Identifier: GPL-2.0-only
//
// modules/mod_webhooks.go — HTTP webhook receiver for GitLab/Grafana.

package modules

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"

	"github.com/brandontroidl/aegis/config"
	"github.com/brandontroidl/noesis/ircv3"
	"github.com/brandontroidl/noesis/server"
)

type Webhooks struct {
	storedCfg config.WebhooksConfig
	enabled        bool
	commitChannel  string
	grafanaChannel string
	httpServer     *http.Server
	gitlabSecret   string
	moo            *Moo
	srv            *server.Server
}

func NewWebhooks(cfg config.WebhooksConfig) *Webhooks { return &Webhooks{storedCfg: cfg} }
func (w *Webhooks) Name() string { return "mod_webhooks" }
func (w *Webhooks) SetMoo(m *Moo) { w.moo = m }

func (w *Webhooks) Init(s *server.Server) error {
	cfg := w.storedCfg
	if !cfg.Enabled { log.Printf("[%s] disabled", w.Name()); return nil }
	w.enabled = true; w.srv = s
	w.commitChannel = cfg.CommitChannel; w.grafanaChannel = cfg.GrafanaChannel; w.gitlabSecret = cfg.GitLabSecret
	addr := cfg.ListenAddr; if addr == "" { addr = ":8199" }
	mux := http.NewServeMux()
	mux.HandleFunc("/gitlab", w.handleGitLab)
	mux.HandleFunc("/grafana", w.handleGrafana)
	mux.HandleFunc("/health", func(rw http.ResponseWriter, r *http.Request) { rw.WriteHeader(200); _, _ = rw.Write([]byte("OK")) })
	w.httpServer = &http.Server{Addr: addr, Handler: mux}
	go func() {
		log.Printf("[%s] HTTP on %s", w.Name(), addr)
		if err := w.httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed { log.Printf("[%s] HTTP error: %v", w.Name(), err) }
	}()
	log.Printf("[%s] initialized commits->%s grafana->%s", w.Name(), w.commitChannel, w.grafanaChannel)
	return nil
}

func (w *Webhooks) send(ch, msg string) {
	if w.moo != nil && w.moo.pc != nil && ch != "" && w.srv != nil { _ = w.srv.SendPrivmsg(w.moo.pc.Numeric, ch, msg) }
}

func (w *Webhooks) handleGitLab(rw http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" { http.Error(rw, "Method not allowed", 405); return }
	if w.gitlabSecret != "" && r.Header.Get("X-Gitlab-Token") != w.gitlabSecret { http.Error(rw, "Unauthorized", 401); return }
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20)); if err != nil { http.Error(rw, "Bad", 400); return }
	var p map[string]interface{}
	if json.Unmarshal(body, &p) != nil { http.Error(rw, "Bad JSON", 400); return }
	switch r.Header.Get("X-Gitlab-Event") {
	case "Push Hook":
		user := jstr(p, "user_name"); proj := jstr(jmap(p, "project"), "name"); ref := strings.TrimPrefix(jstr(p, "ref"), "refs/heads/")
		commits, _ := p["commits"].([]interface{})
		w.send(w.commitChannel, fmt.Sprintf("\x0303[%s]\x03 %s pushed \x02%d\x02 to \x02%s\x02", proj, user, len(commits), ref))
		for i, c := range commits {
			if i >= 3 { break }; cm, _ := c.(map[string]interface{}); id := jstr(cm, "id"); if len(id) > 8 { id = id[:8] }
			msg := strings.SplitN(jstr(cm, "message"), "\n", 2)[0]
			w.send(w.commitChannel, fmt.Sprintf("  \x0306%s\x03 %s", id, msg))
		}
	case "Merge Request Hook":
		w.send(w.commitChannel, fmt.Sprintf("\x0303[%s]\x03 %s %s MR: \x02%s\x02", jstr(jmap(p, "project"), "name"), jstr(jmap(p, "user"), "name"), jstr(jmap(p, "object_attributes"), "action"), jstr(jmap(p, "object_attributes"), "title")))
	case "Pipeline Hook":
		oa := jmap(p, "object_attributes"); st := jstr(oa, "status"); c := "\x0303"; if st == "failed" { c = "\x0304" }
		w.send(w.commitChannel, fmt.Sprintf("\x0303[%s]\x03 Pipeline %s%s\x03 on %s", jstr(jmap(p, "project"), "name"), c, st, jstr(oa, "ref")))
	case "Issue Hook":
		w.send(w.commitChannel, fmt.Sprintf("\x0303[%s]\x03 %s %s issue: \x02%s\x02", jstr(jmap(p, "project"), "name"), jstr(jmap(p, "user"), "name"), jstr(jmap(p, "object_attributes"), "action"), jstr(jmap(p, "object_attributes"), "title")))
	}
	rw.WriteHeader(200)
}

func (w *Webhooks) handleGrafana(rw http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" { http.Error(rw, "Method not allowed", 405); return }
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	var p map[string]interface{}; _ = json.Unmarshal(body, &p)
	st := jstr(p, "state"); c := "\x0303"; if st == "alerting" { c = "\x0304" }
	w.send(w.grafanaChannel, fmt.Sprintf("%s[GRAFANA %s]\x03 %s: %s", c, strings.ToUpper(st), jstr(p, "title"), jstr(p, "message")))
	rw.WriteHeader(200)
}

func jstr(m map[string]interface{}, k string) string { if m == nil { return "" }; v, _ := m[k].(string); return v }
func jmap(m map[string]interface{}, k string) map[string]interface{} { if m == nil { return nil }; v, _ := m[k].(map[string]interface{}); return v }

func (w *Webhooks) RegisterHooks(hm *server.HookManager) {}
func (w *Webhooks) HandleMessage(s *server.Server, msg *ircv3.P10Message) {}
func (w *Webhooks) Shutdown() { if w.httpServer != nil { _ = w.httpServer.Close() }; log.Printf("[%s] shutdown", w.Name()) }
