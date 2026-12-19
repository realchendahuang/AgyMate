// Package hub: isolated profile lifecycle, CDP sync, and hook ingestion HTTP handlers.
package hub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"runtime"
	"strings"
	"time"

	"github.com/realchendahuang/AgyMate/internal/hooks"
	"github.com/realchendahuang/AgyMate/internal/instances"
)

func (s *Server) handleInstanceFocus(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	instList := s.cachedInstancesOrDiscover(s.Config())
	for _, inst := range instList {
		if inst.ID == id {
			if err := instances.FocusWindow(inst); err != nil {
				writeJSONError(w, http.StatusBadRequest, err.Error())
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": id})
			return
		}
	}
	writeJSONError(w, http.StatusNotFound, "instance not found: "+id)
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func (s *Server) schedulePostLaunchSync() {
	bgCtx := s.backgroundCtx()
	if bgCtx.Err() != nil {
		return
	}
	s.spawnBG(func() {
		pctx, pcancel := context.WithTimeout(bgCtx, 15*time.Second)
		s.PollOnce(pctx)
		pcancel()
		for _, delay := range []time.Duration{1500 * time.Millisecond, 3500 * time.Millisecond} {
			if !sleepCtx(bgCtx, delay) {
				return
			}
			ctx, cancel := context.WithTimeout(bgCtx, 6*time.Second)
			if s.Config().CDP.Enabled {
				s.SyncCDPOnce(ctx, false)
			}
			s.PollOnce(ctx)
			cancel()
		}
	})
}

func (s *Server) handleInstanceLaunch(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		Workspace     string `json:"workspace"`
		ForceHeal     bool   `json:"forceHeal"`
		RestartForCDP bool   `json:"restartForCdp"`
	}
	if err := decodeOptionalJSON(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	cfg := s.Config()

	if isProtectedLifecycle(id) {
		useIDE := strings.EqualFold(strings.TrimSpace(id), instances.KindIDE)
		var pid int
		var restarted bool
		var err error
		if req.RestartForCDP {
			pid, restarted, err = instances.RestartMainAppWithCDP(cfg, useIDE, req.Workspace)
		} else {
			pid, _, err = instances.LaunchMainApp(cfg, useIDE, req.Workspace, true)
		}
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.schedulePostLaunchSync()
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":        true,
			"id":        id,
			"pid":       pid,
			"restarted": restarted,
		})
		return
	}

	needOAuthHint := false
	if runtime.GOOS == "darwin" {
		var mainRunning, targetMissingAuth bool
		for _, inst := range s.cachedInstancesOrDiscover(cfg) {
			if inst.ID == instances.KindMain && inst.Running {
				mainRunning = true
			}
			if inst.ID == id && inst.AuthState == "missing" {
				targetMissingAuth = true
			}
		}
		needOAuthHint = mainRunning && targetMissingAuth
	}

	restarted := false
	if req.RestartForCDP {
		for _, inst := range instances.DiscoverAll(cfg) {
			if inst.ID == id && inst.Running && inst.CDPPort == 0 {
				if err := instances.StopProfile(cfg, id, false); err != nil {
					writeJSONError(w, http.StatusBadRequest, err.Error())
					return
				}
				if !sleepCtx(r.Context(), 300*time.Millisecond) {
					writeJSONError(w, http.StatusRequestTimeout, "request canceled before relaunch")
					return
				}
				restarted = true
				break
			}
		}
	}

	pid, err := instances.LaunchProfile(cfg, id, req.Workspace, req.ForceHeal)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, instances.ErrReadOnlyLifecycle) {
			status = http.StatusForbidden
		}
		writeJSONError(w, status, err.Error())
		return
	}
	s.schedulePostLaunchSync()
	resp := map[string]any{"ok": true, "id": id, "pid": pid, "restarted": restarted}
	if needOAuthHint {
		resp["oauthHint"] = fmt.Sprintf("已启动 %s · 首次登录若浏览器回调跳回系统默认 Antigravity，请先退出该窗口完成一次授权", id)
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleInstanceStop(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if isProtectedLifecycle(id) {
		writeJSONError(w, http.StatusForbidden, instances.ErrReadOnlyLifecycle.Error())
		return
	}
	var req struct {
		Force bool `json:"force"`
	}
	if err := decodeOptionalJSON(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	if err := instances.StopProfile(s.Config(), id, req.Force); err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, instances.ErrReadOnlyLifecycle) {
			status = http.StatusForbidden
		}
		writeJSONError(w, status, err.Error())
		return
	}
	s.schedulePollAsync(false)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": id})
}

func (s *Server) handleInstanceHeal(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if isProtectedLifecycle(id) {
		writeJSONError(w, http.StatusForbidden, instances.ErrReadOnlyLifecycle.Error())
		return
	}
	var req struct {
		Force           bool   `json:"force"`
		UpgradePolicy   string `json:"upgradePolicy"`
		MigrateShadowed bool   `json:"migrateShadowed"`
		SkipGeminiSync  bool   `json:"skipGeminiSync"`
		UpgradeLinks    bool   `json:"upgradeLinks"`
		SyncEnv         bool   `json:"syncEnv"`
	}
	if err := decodeOptionalJSON(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	policy := strings.ToLower(strings.TrimSpace(req.UpgradePolicy))
	if policy != "" && policy != instances.SymlinkPolicyFull && policy != instances.SymlinkPolicyMinimal && policy != instances.SymlinkPolicyNone {
		writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("invalid upgradePolicy %q (want full|minimal|none)", req.UpgradePolicy))
		return
	}
	opts := instances.HealOptions{
		Force:           req.Force,
		UpgradePolicy:   policy,
		MigrateShadowed: req.MigrateShadowed,
		SkipGeminiSync:  req.SkipGeminiSync,
	}
	if req.UpgradeLinks || req.SyncEnv {
		if opts.UpgradePolicy == "" {
			opts.UpgradePolicy = instances.SymlinkPolicyFull
		}
		opts.MigrateShadowed = true
	}
	rep, err := instances.HealProfileWithOptions(s.Config(), id, opts)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, instances.ErrReadOnlyLifecycle) {
			status = http.StatusForbidden
		}
		writeJSONError(w, status, err.Error())
		return
	}
	s.schedulePollAsync(false)
	writeJSON(w, http.StatusOK, rep)
}

func (s *Server) handleInstanceDelete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if isProtectedLifecycle(id) {
		writeJSONError(w, http.StatusForbidden, instances.ErrReadOnlyLifecycle.Error())
		return
	}
	var req struct {
		Force bool `json:"force"`
	}
	if err := decodeOptionalJSON(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	cfg := s.Config()
	if err := instances.DeleteProfile(cfg, id, req.Force); err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, instances.ErrReadOnlyLifecycle) {
			status = http.StatusForbidden
		}
		writeJSONError(w, status, err.Error())
		return
	}
	resp := map[string]any{"ok": true, "id": id}
	if _, herr := hooks.InstallHooks(cfg, ""); herr != nil {
		resp["hooksWarning"] = herr.Error()
	}
	s.schedulePollAsync(false)
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleProfileCreate(w http.ResponseWriter, r *http.Request) {
	var opts instances.CreateProfileOpts
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&opts); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	if isProtectedLifecycle(opts.Name) {
		writeJSONError(w, http.StatusForbidden, instances.ErrReadOnlyLifecycle.Error())
		return
	}
	cfg := s.Config()
	meta, err := instances.CreateProfile(cfg, opts)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	resp := map[string]any{
		"ok":   true,
		"meta": meta,
	}
	if _, herr := hooks.InstallHooks(cfg, ""); herr != nil {
		resp["hooksWarning"] = herr.Error()
	}
	var pid int
	if opts.Launch {
		var lerr error
		pid, lerr = instances.LaunchProfile(cfg, opts.Name, opts.WorkspacePath, false)
		if lerr != nil {
			resp["launchError"] = lerr.Error()
		}
		s.schedulePostLaunchSync()
	} else {
		s.schedulePollAsync(false)
	}
	resp["pid"] = pid
	writeJSON(w, http.StatusOK, resp)
}

// handleInstancesSync converges isolated profiles to the installed Antigravity bundle.
// Stopped profiles are healed in place (safe); pass restart=true to gracefully restart
// running windows so they load the new binary and shed stale Chromium caches.
func (s *Server) handleInstancesSync(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Profiles       []string `json:"profiles"`
		Restart        bool     `json:"restart"`
		RestartRunning bool     `json:"restartRunning"`
	}
	if err := decodeOptionalJSON(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	for _, id := range req.Profiles {
		if isProtectedLifecycle(id) {
			writeJSONError(w, http.StatusForbidden, instances.ErrReadOnlyLifecycle.Error())
			return
		}
		if err := instances.ValidateProfileName(id); err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
	}

	cfg := s.Config()
	rep := instances.SyncProfiles(cfg, instances.SyncOptions{
		Profiles:       req.Profiles,
		RestartRunning: req.Restart || req.RestartRunning,
	})
	s.mu.Lock()
	s.lastVersionSync = &rep
	s.lastVersionSyncAt = time.Now().Unix()
	s.mu.Unlock()

	if rep.Restarted > 0 {
		s.schedulePostLaunchSync()
	} else {
		s.schedulePollAsync(false)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"report": rep,
	})
}

// handleInstancesResume relaunches the profiles that were running immediately before the last
// detected client update. With an explicit profiles list it launches exactly those slots.
func (s *Server) handleInstancesResume(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Profiles []string `json:"profiles"`
	}
	if err := decodeOptionalJSON(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	cfg := s.Config()

	ids := req.Profiles
	if len(ids) == 0 {
		if vu, ok := s.state.VersionUpdate(); ok {
			ids = vu.ResumeCandidates
		}
	}
	for _, id := range ids {
		if isProtectedLifecycle(id) {
			writeJSONError(w, http.StatusForbidden, instances.ErrReadOnlyLifecycle.Error())
			return
		}
		if err := instances.ValidateProfileName(id); err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if len(ids) == 0 {
		writeJSONError(w, http.StatusBadRequest, "没有可恢复的更新前窗口")
		return
	}

	started, skipped, errs := instances.ResumeProfiles(cfg, ids)
	if len(started) > 0 {
		s.schedulePostLaunchSync()
	} else {
		s.schedulePollAsync(false)
	}
	// Dismiss the banner only when the restore actually started windows or nothing failed.
	if len(started) > 0 || len(errs) == 0 {
		s.state.AckVersionUpdate(time.Now())
		_ = s.state.SaveIfDirty()
	}
	s.broadcast("overview")

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"started": started,
		"skipped": skipped,
		"errors":  errs,
	})
}

// handleVersionAck dismisses the detected-update banner without launching anything.
func (s *Server) handleVersionAck(w http.ResponseWriter, _ *http.Request) {
	s.state.AckVersionUpdate(time.Now())
	_ = s.state.SaveIfDirty()
	s.broadcast("overview")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// handleInstanceRestart gracefully restarts one isolated profile so it loads the newly
// installed bundle. LaunchProfile heals (purges stale caches, stamps the version) between
// stop and start, so this is the single-window equivalent of a post-update sync.
func (s *Server) handleInstanceRestart(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if isProtectedLifecycle(id) {
		writeJSONError(w, http.StatusForbidden, instances.ErrReadOnlyLifecycle.Error())
		return
	}
	if err := instances.ValidateProfileName(id); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	cfg := s.Config()
	restarted := false
	for _, inst := range instances.DiscoverAll(cfg) {
		if inst.ID != id || inst.Kind != instances.KindProfile {
			continue
		}
		if inst.Running {
			if err := instances.StopProfile(cfg, id, false); err != nil {
				writeJSONError(w, http.StatusBadRequest, err.Error())
				return
			}
			if !sleepCtx(r.Context(), 300*time.Millisecond) {
				writeJSONError(w, http.StatusRequestTimeout, "request canceled before relaunch")
				return
			}
			restarted = true
		}
		break
	}

	pid, err := instances.LaunchProfile(cfg, id, "", false)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.schedulePostLaunchSync()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"id":        id,
		"pid":       pid,
		"restarted": restarted,
	})
}

func (s *Server) handleCDPInjectNow(w http.ResponseWriter, r *http.Request) {
	s.waitBootPoll(r.Context())
	targets := s.SyncCDPOnce(r.Context(), true)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"targets": targets,
	})
}

func (s *Server) handleHooksIngest(w http.ResponseWriter, r *http.Request) {
	var ev hooks.EventPayload
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&ev); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	if ev.InstanceID == "" {
		ev.InstanceID = hooks.InferInstanceIDForDir(s.Config().Paths.ProfilesDir, ev)
	}
	sess := s.tracker.Ingest(ev)
	s.broadcast("sessions")
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"session": sess,
	})
}

func isProtectedLifecycle(id string) bool {
	low := strings.ToLower(strings.TrimSpace(id))
	return low == instances.KindMain || low == instances.KindIDE
}
