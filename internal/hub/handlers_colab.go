// Package hub: Google Colab OAuth2, compute pool, and VM teardown HTTP handlers.
package hub

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net/http"
	"os/exec"
	"runtime"
	"strings"

	"github.com/realchendahuang/AgyMate/internal/colab"
	"github.com/realchendahuang/AgyMate/internal/config"
)

func (s *Server) handleColabGet(w http.ResponseWriter, r *http.Request) {
	force := r.URL.Query().Get("refresh") == "1"
	snap := s.colabCollector.Probe(r.Context(), s.Config().Colab, force)
	if force {
		s.broadcast("overview")
	}
	writeJSON(w, http.StatusOK, snap)
}

func (s *Server) handleColabNuke(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Account string `json:"account"`
	}
	if err := decodeOptionalJSON(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	res, snap, err := s.colabCollector.NukeAccount(r.Context(), s.Config().Colab, req.Account)
	s.broadcast("overview")
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"ok":    false,
			"error": err.Error(),
			"nuke":  res,
			"colab": snap,
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":    true,
		"nuke":  res,
		"colab": snap,
	})
}

func (s *Server) handleColabAccountLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		LoginHint   string `json:"loginHint"`
		OpenBrowser *bool  `json:"openBrowser"`
	}
	if err := decodeOptionalJSON(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	openBrowser := true
	if req.OpenBrowser != nil {
		openBrowser = *req.OpenBrowser
	}
	authURL, state, err := s.colabCollector.StartOAuthFlow(s.Config().ListenAddr, req.LoginHint)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	opened := false
	if openBrowser {
		opened = openURLInBrowser(authURL) == nil
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"authUrl": authURL,
		"state":   state,
		"opened":  opened,
	})
}

func (s *Server) handleColabOAuthCallback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if oauthErr := strings.TrimSpace(q.Get("error")); oauthErr != "" {
		msg := firstNonEmpty(q.Get("error_description"), oauthErr)
		writeOAuthResultHTML(w, http.StatusBadRequest, false, "授权未完成", msg)
		return
	}
	acc, err := s.colabCollector.CompleteOAuthFlow(r.Context(), q.Get("code"), q.Get("state"))
	if err != nil {
		writeOAuthResultHTML(w, http.StatusBadRequest, false, "授权失败", err.Error())
		return
	}

	s.state.SetColabHidden(acc.Email, false)
	_ = s.state.Save()

	s.cfgMu.Lock()
	if !s.cfg.Colab.Enabled {
		next := s.cfg
		next.Colab.Enabled = true
		if serr := config.Save(next); serr == nil {
			s.cfg = next
		}
	}
	s.cfgMu.Unlock()
	go s.PollOnceWithForce(context.Background(), true)

	writeOAuthResultHTML(w, http.StatusOK, true, "Colab 账号已绑定", fmt.Sprintf("%s 已接入 AgyMate 算力池，可关闭此标签页返回面板。", acc.Email))
}

func (s *Server) handleColabAccountRemove(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email string `json:"email"`
	}
	if err := decodeOptionalJSON(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	email := strings.TrimSpace(req.Email)
	if email == "" {
		writeJSONError(w, http.StatusBadRequest, "email is required")
		return
	}
	removed, err := s.colabCollector.RemoveAccount(email)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.state.SetColabHidden(email, true)
	_ = s.state.Save()

	snap := s.colabCollector.Probe(r.Context(), s.Config().Colab, true)
	s.broadcast("overview")
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"removed": removed,
		"colab":   snap,
	})
}

func writeOAuthResultHTML(w http.ResponseWriter, status int, ok bool, title, detail string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	accentLight := "#3c6e5d"
	accentDark := "#84bfa9"
	if !ok {
		accentLight = "#bf4d43"
		accentDark = "#e37368"
	}
	autoClose := ""
	if ok {
		autoClose = `<script>setTimeout(function(){try{window.close();}catch(e){}}, 1200);</script>`
	}
	_, _ = fmt.Fprintf(w, `<!DOCTYPE html><html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>%s · AgyMate</title><style>:root{color-scheme:light dark;--bg:#faf9f5;--card:#ffffff;--border:#e8e6dc;--ink:#141413;--muted:#5e5d59;--accent:%s}@media(prefers-color-scheme:dark){:root{--bg:#262624;--card:#30302e;--border:#3d3d3a;--ink:#faf9f5;--muted:#9c9a92;--accent:%s}}*{box-sizing:border-box}body{margin:0;min-height:100vh;display:flex;align-items:center;justify-content:center;padding:24px;background:var(--bg);color:var(--ink);font-family:"Inter",system-ui,-apple-system,"PingFang SC","Noto Sans SC",sans-serif;-webkit-font-smoothing:antialiased}.card{max-width:420px;width:100%%;padding:24px 26px;border:1px solid var(--border);border-radius:16px;background:var(--card)}.head{display:flex;align-items:center;gap:10px;margin-bottom:10px}.ray{width:17px;height:17px;color:#d97757;flex:none}h2{margin:0;font-family:"Newsreader",Georgia,"PingFang SC","Noto Sans SC",serif;font-size:19px;font-weight:500;color:var(--accent)}p{margin:0;font-size:13.5px;line-height:1.65;color:var(--muted)}</style></head><body><div class="card"><div class="head"><svg class="ray" viewBox="0 0 24 24" fill="none" aria-hidden="true"><g stroke="currentColor" stroke-width="1.75" stroke-linecap="round"><line x1="12" y1="2.5" x2="12" y2="7.5"/><line x1="12" y1="16.5" x2="12" y2="21.5"/><line x1="3.8" y1="7.2" x2="8.1" y2="9.7"/><line x1="15.9" y1="14.3" x2="20.2" y2="16.8"/><line x1="20.2" y1="7.2" x2="15.9" y2="9.7"/><line x1="8.1" y1="14.3" x2="3.8" y2="16.8"/></g></svg><h2>%s</h2></div><p>%s</p></div>%s</body></html>`,
		html.EscapeString(title),
		accentLight,
		accentDark,
		html.EscapeString(title),
		html.EscapeString(detail),
		autoClose,
	)
}

func resolveColabForAccount(colabSnap colab.Snapshot, account string) *colab.Snapshot {
	if !colabSnap.Enabled {
		return nil
	}
	target := strings.TrimSpace(account)
	if len(colabSnap.Accounts) > 0 {
		if target == "" {
			return nil
		}
		for i := range colabSnap.Accounts {
			ca := &colabSnap.Accounts[i]
			if ca.OK && strings.EqualFold(strings.TrimSpace(ca.Account), target) {
				return ca
			}
		}
		return nil
	}
	if !colabSnap.OK {
		return nil
	}
	cliAcct := strings.TrimSpace(colabSnap.Account)
	if cliAcct == "" || (target != "" && strings.EqualFold(cliAcct, target)) {
		return &colabSnap
	}
	return nil
}

func openURLInBrowser(targetURL string) error {
	targetURL = strings.TrimSpace(targetURL)
	if targetURL == "" {
		return errors.New("empty url")
	}
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("open", targetURL).Start()
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", targetURL).Start()
	default:
		return exec.Command("xdg-open", targetURL).Start()
	}
}
