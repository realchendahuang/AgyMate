// Package hub: health, doctor, configuration, and notification test HTTP handlers.
package hub

import (
	"context"
	"fmt"
	"github.com/realchendahuang/AgyMate/internal/config"
	"github.com/realchendahuang/AgyMate/internal/doctor"
	"github.com/realchendahuang/AgyMate/internal/instances"
	"github.com/realchendahuang/AgyMate/internal/version"
	"html"
	"io"
	"net/http"
	"strings"
	"time"
)

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	cfg := s.Config()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"version":     version.Version,
		"fullVersion": version.Full(),
		"commit":      version.EffectiveCommit(),
		"buildTime":   version.BuildTime,
		"listenAddr":  cfg.ListenAddr,
		"startedAt":   s.startedAt,
	})
}

func (s *Server) doctorInstances(cfg config.Config) []instances.Instance {
	instList := instances.DiscoverAll(cfg)
	s.mu.RLock()
	prevByID := make(map[string]instances.Instance, len(s.instList))
	for _, it := range s.instList {
		prevByID[it.ID] = it
	}
	snaps := make(map[string]string, len(s.snapshots))
	for id, sp := range s.snapshots {
		if em := strings.TrimSpace(sp.Email); em != "" {
			snaps[id] = em
		}
	}
	s.mu.RUnlock()

	for i := range instList {
		inst := &instList[i]
		if !inst.Running || inst.Kind != instances.KindProfile || inst.SandboxAccount == "" {
			continue
		}
		liveEmail := snaps[inst.ID]
		if liveEmail == "" {
			if prev, ok := prevByID[inst.ID]; ok {
				liveEmail = strings.TrimSpace(prev.AccountMismatch)
			}
		}
		if liveEmail != "" && !strings.EqualFold(liveEmail, inst.SandboxAccount) {
			inst.Account = inst.SandboxAccount
			inst.AccountMismatch = liveEmail
		}
	}
	return instList
}

func (s *Server) refreshDoctor(cfg config.Config) doctor.Report {
	instList := s.doctorInstances(cfg)
	rep := doctor.RunChecks(cfg, instList, s.cdpWatcher.LastStatus())
	s.mu.Lock()
	s.doctorRep = rep
	s.lastDocCheck = time.Now().Unix()
	s.mu.Unlock()
	return rep
}

func (s *Server) handleDoctor(w http.ResponseWriter, _ *http.Request) {
	cfg := s.Config()
	rep := s.refreshDoctor(cfg)
	writeJSON(w, http.StatusOK, rep)
}

func (s *Server) handleDoctorFix(w http.ResponseWriter, r *http.Request) {
	cfg := s.Config()
	fixRep := doctor.FixSafe(cfg, "")
	s.PollOnce(r.Context())
	docRep := s.refreshDoctor(cfg)
	writeJSON(w, http.StatusOK, map[string]any{
		"fix":    fixRep,
		"doctor": docRep,
	})
}

func (s *Server) handleGetConfig(w http.ResponseWriter, r *http.Request) {
	cfg := s.Config()
	wantMask := r.URL.Query().Get("masked") == "1" || !s.hasValidAuthToken(r)
	if wantMask {
		cfg = cfg.MaskedCopy()
	}
	writeJSON(w, http.StatusOK, cfg)
}

func (s *Server) handlePutConfig(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxOptionalJSONBytes+1))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "配置文件读取失败: "+err.Error())
		return
	}
	if len(raw) > maxOptionalJSONBytes {
		writeJSONError(w, http.StatusBadRequest, "配置文件 JSON 体积超出限制")
		return
	}

	s.cfgSaveMu.Lock()
	cur := s.Config()
	next := cur
	if err := next.ApplyJSONUpdate(raw); err != nil {
		s.cfgSaveMu.Unlock()
		writeJSONError(w, http.StatusBadRequest, "配置文件 JSON 解析失败: "+err.Error())
		return
	}

	if next.ListenAddr == "" {
		next.ListenAddr = cur.ListenAddr
	}
	if err := config.ValidateListenAddr(next.ListenAddr); err != nil {
		s.cfgSaveMu.Unlock()
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	next.Language = config.NormalizeLanguage(next.Language)
	if next.PollIntervalSec < 5 {
		next.PollIntervalSec = 5
	} else if next.PollIntervalSec > 120 {
		next.PollIntervalSec = 120
	}
	if next.ContextWarnPct <= 0 || next.ContextWarnPct > 100 {
		next.ContextWarnPct = 80
	}
	if next.QuotaWarnPct <= 0 || next.QuotaWarnPct > 100 {
		next.QuotaWarnPct = 20
	}
	next.CDP.HUDPosition = config.NormalizeHUDPosition(next.CDP.HUDPosition)
	next.Desktop.MenuBarMode = config.NormalizeMenuBarMode(next.Desktop.MenuBarMode)
	next.Pricing.Mode = config.NormalizePricingMode(next.Pricing.Mode)
	next.Pricing.Currency = config.NormalizeCurrency(next.Pricing.Currency)
	next.Webhook.Format = config.NormalizeWebhookFormat(next.Webhook.Format)
	if next.Pricing.USDToCNY <= 0 {
		next.Pricing.USDToCNY = 7.20
	}
	if next.Pricing.UltraMonthlyUSD < 0 {
		next.Pricing.UltraMonthlyUSD = 0
	}
	if next.Paths.MainAppPath == "" {
		next.Paths.MainAppPath = cur.Paths.MainAppPath
	}
	if next.Paths.IDEAppPath == "" {
		next.Paths.IDEAppPath = cur.Paths.IDEAppPath
	}
	if next.Paths.ProfilesDir == "" {
		next.Paths.ProfilesDir = cur.Paths.ProfilesDir
	}
	if _, err := instances.ValidateProfilesDir(next.Paths.ProfilesDir); err != nil {
		s.cfgSaveMu.Unlock()
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	if cur.Telegram.BotToken != "" && next.Telegram.BotToken == config.MaskSecret(cur.Telegram.BotToken) {
		next.Telegram.BotToken = cur.Telegram.BotToken
	}
	if cur.Webhook.Secret != "" && next.Webhook.Secret == config.MaskSecret(cur.Webhook.Secret) {
		next.Webhook.Secret = cur.Webhook.Secret
	}
	next.Dock.StateDir = strings.TrimSpace(next.Dock.StateDir)
	next.Dock.OffloadMode = config.NormalizeDockOffloadMode(next.Dock.OffloadMode, next.Dock.Enabled)
	next.Dock.Enabled = next.Dock.OffloadMode != config.DockOffloadOff
	next.Dock.SlotOverflowPolicy = config.NormalizeDockOverflowPolicy(next.Dock.SlotOverflowPolicy)
	next.Dock.MaxRunning = config.NormalizeDockMaxRunning(next.Dock.MaxRunning)
	if next.Dock.MaxIdlePerMount < 1 {
		next.Dock.MaxIdlePerMount = 3
	}
	if next.Dock.DefaultTimeoutMin <= 0 {
		next.Dock.DefaultTimeoutMin = 15
	}
	if err := config.Save(next); err != nil {
		s.cfgSaveMu.Unlock()
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.cfgMu.Lock()
	s.cfg = next
	s.cfgMu.Unlock()
	s.cfgSaveMu.Unlock()
	if s.dockMgr != nil {
		s.dockMgr.Configure(next.Dock.Enabled, dockEngineConfigFromApp(next, s.handleDockEvent))
	}
	s.broadcast("overview")
	s.broadcast("dock")

	cdpWasEnabled := cur.CDP.Enabled
	s.spawnBG(func() {
		bgCtx := s.backgroundCtx()
		if bgCtx.Err() != nil {
			return
		}
		if next.CDP.Enabled {
			// Push immediate forced CDP sync first so position/currency/HUD toggle reflects without waiting on RPC poll.
			sctx, cancel := context.WithTimeout(bgCtx, 10*time.Second)
			s.SyncCDPOnce(sctx, true)
			cancel()
		} else if cdpWasEnabled {
			// User disabled CDP entirely: tear down any existing window HUDs cleanly.
			sctx, cancel := context.WithTimeout(bgCtx, 10*time.Second)
			s.cdpSyncMu.Lock()
			instList := s.cachedInstancesOrDiscover(next)
			teardownCfg := next
			teardownCfg.CDP.Enabled = true
			teardownCfg.CDP.WindowHUD = false
			res := s.cdpWatcher.SyncAllDetailed(sctx, instList, teardownCfg, nil, true)
			s.cdpSyncMu.Unlock()
			cancel()
			if res.TargetsChanged || res.HUDPushed {
				s.broadcast("cdp")
			}
		}
		pctx, pcancel := context.WithTimeout(bgCtx, 20*time.Second)
		s.PollOnce(pctx)
		pcancel()
		if next.CDP.Enabled && bgCtx.Err() == nil {
			sctx, scancel := context.WithTimeout(bgCtx, 10*time.Second)
			s.SyncCDPOnce(sctx, false)
			scancel()
		}
	})
	writeJSON(w, http.StatusOK, next.MaskedCopy())
}

func (s *Server) handleNotifyTest(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Channel       string `json:"channel"` // "" (auto) | "telegram" | "webhook"
		BotToken      string `json:"botToken"`
		ChatID        string `json:"chatId"`
		WebhookURL    string `json:"webhookUrl"`
		WebhookFormat string `json:"webhookFormat"`
		WebhookSecret string `json:"webhookSecret"`
	}
	if err := decodeOptionalJSON(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	cfg := s.Config()

	channel := strings.ToLower(strings.TrimSpace(req.Channel))
	if channel == "" && strings.TrimSpace(req.WebhookURL) != "" && strings.TrimSpace(req.BotToken) == "" && strings.TrimSpace(req.ChatID) == "" {
		channel = "webhook"
	}

	if channel == "webhook" {
		whURL := firstNonEmpty(req.WebhookURL, cfg.Webhook.URL)
		whFmt := firstNonEmpty(req.WebhookFormat, cfg.Webhook.Format)
		whSec := req.WebhookSecret
		if whSec == "" || (cfg.Webhook.Secret != "" && whSec == config.MaskSecret(cfg.Webhook.Secret)) {
			whSec = cfg.Webhook.Secret
		}
		msg := fmt.Sprintf("🛸 <b>AgyMate · Webhook 通道验证成功</b>\n实例监听: <code>%s</code>\n时间: <code>%s</code>",
			html.EscapeString(cfg.ListenAddr), time.Now().Format("2006-01-02 15:04:05"))
		if err := s.notifier.SendWebhook(r.Context(), whURL, whFmt, whSec, "AgyMate Webhook Test", msg); err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "channel": "webhook"})
		return
	}

	tok := req.BotToken
	if tok == "" || (cfg.Telegram.BotToken != "" && tok == config.MaskSecret(cfg.Telegram.BotToken)) {
		tok = cfg.Telegram.BotToken
	}
	chatID := req.ChatID
	if chatID == "" {
		chatID = cfg.Telegram.ChatID
	}
	msg := fmt.Sprintf("🛸 <b>AgyMate · Telegram 通道验证成功</b>\n实例监听: <code>%s</code>\n时间: <code>%s</code>",
		html.EscapeString(cfg.ListenAddr), time.Now().Format("2006-01-02 15:04:05"))
	if err := s.notifier.SendHTML(r.Context(), tok, chatID, msg); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "channel": "telegram"})
}
