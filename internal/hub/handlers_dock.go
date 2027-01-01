// Package hub: Pure Go GeminiDock background subagent HTTP API handlers and alert bridge.
package hub

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/realchendahuang/AgyMate/internal/config"
	"github.com/realchendahuang/AgyMate/internal/dock"
	"github.com/realchendahuang/AgyMate/internal/notify"
)

func dockEngineConfigFromApp(cfg config.Config, onEvent func(dock.Event)) dock.EngineConfig {
	autoRestart := cfg.Dock.AutoRestart
	return dock.EngineConfig{
		StateDir:           cfg.Dock.StateDir,
		ParentRoots:        cfg.Dock.ParentRoots,
		MaxIdlePerMount:    cfg.Dock.MaxIdlePerMount,
		AutoRestart:        &autoRestart,
		OffloadMode:        cfg.Dock.OffloadMode,
		SlotOverflowPolicy: cfg.Dock.SlotOverflowPolicy,
		MaxRunning:         cfg.Dock.MaxRunning,
		OnEvent:            onEvent,
	}
}

func writeDockDispatchError(w http.ResponseWriter, err error) {
	var be *dock.DispatchBlockedError
	if errors.As(err, &be) && be != nil {
		status := http.StatusConflict
		if be.ExitCode == dock.ExitSlotsFull {
			status = http.StatusTooManyRequests
		}
		writeJSON(w, status, map[string]any{
			"ok":              false,
			"code":            be.ExitCode,
			"fallback_action": be.FallbackAction,
			"fallback_reason": be.FallbackReason,
			"slots_running":   be.SlotsRunning,
			"slots_max":       be.SlotsMax,
			"slots_available": be.SlotsAvailable,
			"overflow_items":  be.OverflowItems,
			"error":           be.Message,
		})
		return
	}
	writeJSONError(w, http.StatusBadRequest, err.Error())
}

func (s *Server) handleDockMode(w http.ResponseWriter, r *http.Request) {
	var req struct {
		OffloadMode        *string `json:"offloadMode"`
		SlotOverflowPolicy *string `json:"slotOverflowPolicy"`
		MaxRunning         *int    `json:"maxRunning"`
		QuitApp            bool    `json:"quitApp"`
	}
	if err := decodeOptionalJSON(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}

	var newMode string
	if req.OffloadMode != nil {
		m := strings.ToLower(strings.TrimSpace(*req.OffloadMode))
		switch m {
		case config.DockOffloadAuto, config.DockOffloadOn, config.DockOffloadOff:
			newMode = m
		default:
			writeJSONError(w, http.StatusBadRequest, "invalid offloadMode: must be auto, on, or off")
			return
		}
	}

	var newPolicy string
	if req.SlotOverflowPolicy != nil {
		p := strings.ToLower(strings.TrimSpace(*req.SlotOverflowPolicy))
		switch p {
		case config.DockOverflowFallback, config.DockOverflowQueue:
			newPolicy = p
		default:
			writeJSONError(w, http.StatusBadRequest, "invalid slotOverflowPolicy: must be fallback or queue")
			return
		}
	}

	if req.MaxRunning != nil {
		if *req.MaxRunning < 1 || *req.MaxRunning > config.DefaultDockMaxRunning {
			writeJSONError(w, http.StatusBadRequest, "invalid maxRunning: must be between 1 and 15")
			return
		}
	}

	s.cfgSaveMu.Lock()
	next := s.Config()
	if req.OffloadMode != nil {
		next.Dock.OffloadMode = newMode
		next.Dock.Enabled = next.Dock.OffloadMode != config.DockOffloadOff
	} else {
		next.Dock.OffloadMode = config.NormalizeDockOffloadMode(next.Dock.OffloadMode, next.Dock.Enabled)
		next.Dock.Enabled = next.Dock.OffloadMode != config.DockOffloadOff
	}
	if req.SlotOverflowPolicy != nil {
		next.Dock.SlotOverflowPolicy = newPolicy
	} else {
		next.Dock.SlotOverflowPolicy = config.NormalizeDockOverflowPolicy(next.Dock.SlotOverflowPolicy)
	}
	if req.MaxRunning != nil {
		next.Dock.MaxRunning = *req.MaxRunning
	} else {
		next.Dock.MaxRunning = config.NormalizeDockMaxRunning(next.Dock.MaxRunning)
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

	var quitErr error
	if req.QuitApp {
		quitErr = dock.QuitGeminiApp(r.Context())
		if s.dockMgr != nil {
			s.dockMgr.InvalidateSnapshot()
		}
	}

	var snap dock.Snapshot
	if s.dockMgr != nil {
		snap = s.dockMgr.Snapshot(r.Context(), false)
	}

	s.broadcast("dock")
	s.broadcast("overview")
	s.broadcast("config")

	resp := map[string]any{
		"ok":         true,
		"dockConfig": next.Dock,
		"dock":       snap,
	}
	if req.QuitApp {
		resp["quitAppOk"] = quitErr == nil
		if quitErr != nil {
			resp["quitAppError"] = quitErr.Error()
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleDockEvent(ev dock.Event) {
	s.broadcast("dock")
	s.broadcast("overview")

	cfg := s.Config()
	if !cfg.HasAnyNotificationChannel() {
		return
	}
	switch ev.Kind {
	case dock.EventTaskDone:
		if cfg.Dock.NotifyOnDone {
			msg := notify.FormatDockTaskDone(ev.TaskID, ev.Title, ev.Dir, ev.ConvID, ev.ElapsedSec)
			s.sendAlertAsync(cfg, "AgyMate Dock Task Done", msg)
		}
	case dock.EventTaskNeedsAttention:
		if cfg.Dock.NotifyOnAttention {
			msg := notify.FormatDockNeedsAttention(ev.TaskID, ev.Title, ev.Dir, ev.ConvID, ev.Message)
			s.sendAlertAsync(cfg, "AgyMate Dock Needs Attention", msg)
		}
	case dock.EventTaskFailed, dock.EventTaskTimeout:
		if cfg.Dock.NotifyOnFailure {
			msg := notify.FormatDockTaskFailed(ev.TaskID, ev.Title, ev.Dir, ev.ConvID, ev.Message, ev.ExitCode)
			s.sendAlertAsync(cfg, "AgyMate Dock Task Failed", msg)
		}
	case dock.EventCircuitPaused:
		if cfg.Dock.NotifyOnFailure {
			msg := notify.FormatDockCircuitPaused(ev.Message)
			s.sendAlertAsync(cfg, "AgyMate Dock Paused", msg)
		}
	}
}

func (s *Server) handleDockGet(w http.ResponseWriter, r *http.Request) {
	refresh := r.URL.Query().Get("refresh") == "1"
	if refresh {
		// Active refresh invokes the local AX helper subprocess and broadcasts SSE;
		// require the local token so unauthenticated GET callers cannot trigger side-effects.
		if !s.requireMutationAuth(w, r) {
			return
		}
	}
	snap := s.dockMgr.Snapshot(r.Context(), refresh)
	if refresh {
		s.broadcast("dock")
	}
	writeJSON(w, http.StatusOK, snap)
}

func (s *Server) handleGeminiDockFleet(w http.ResponseWriter, r *http.Request) {
	refresh := r.URL.Query().Get("refresh") == "1"
	limit := 15
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	snap := s.fleetCollector.Collect(refresh, limit)
	if refresh && s.hasValidAuthToken(r) {
		s.broadcast("dock")
	}
	writeJSON(w, http.StatusOK, snap)
}

func (s *Server) handleDockTaskDetail(w http.ResponseWriter, r *http.Request) {
	taskID := strings.TrimSpace(r.PathValue("id"))
	if err := dock.ValidateTaskID(taskID); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	art, err := s.dockMgr.ReadTaskArtifacts(taskID)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, art)
}

func (s *Server) handleDockDispatch(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Dir             string  `json:"dir"`
		BriefText       string  `json:"briefText"`
		ConvID          string  `json:"convId"`
		ConvTitle       string  `json:"convTitle"`
		Line            string  `json:"line"`
		TimeoutMin      float64 `json:"timeoutMin"`
		QualityGate     bool    `json:"qualityGate"`
		AllowFolderMenu bool    `json:"allowFolderMenu"`
		Backend         string  `json:"backend"`
		OnFull          string  `json:"onFull"`
		ForceOffload    bool    `json:"forceOffload"`
	}
	if err := decodeOptionalJSON(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	if eng := s.dockMgr.Engine(); eng != nil {
		if be := eng.EvaluateOffloadGate(req.Backend, req.ForceOffload); be != nil {
			writeDockDispatchError(w, be)
			return
		}
		if be := eng.EvaluateSlotGate(req.OnFull); be != nil {
			writeDockDispatchError(w, be)
			return
		}
	}
	cfg := s.Config()
	timeout := req.TimeoutMin
	if timeout <= 0 {
		timeout = cfg.Dock.DefaultTimeoutMin
	}
	if timeout <= 0 {
		timeout = dock.DefaultTimeoutMin
	}
	taskID, err := s.dockMgr.StartAsyncTask(s.backgroundCtx(), dock.RunOptions{
		Dir:             strings.TrimSpace(req.Dir),
		BriefText:       req.BriefText,
		ConvID:          strings.TrimSpace(req.ConvID),
		ConvTitle:       strings.TrimSpace(req.ConvTitle),
		Line:            strings.TrimSpace(req.Line),
		TimeoutMin:      timeout,
		QualityGate:     req.QualityGate,
		AllowFolderMenu: req.AllowFolderMenu,
		Backend:         strings.TrimSpace(req.Backend),
		OnFull:          strings.TrimSpace(req.OnFull),
		ForceOffload:    req.ForceOffload,
		ManagedByHub:    true,
	})
	if err != nil {
		writeDockDispatchError(w, err)
		return
	}
	s.broadcast("dock")
	writeJSON(w, http.StatusAccepted, map[string]any{
		"ok":     true,
		"taskId": taskID,
		"dock":   s.dockMgr.Snapshot(r.Context(), false),
	})
}

func (s *Server) handleDockTaskStop(w http.ResponseWriter, r *http.Request) {
	taskID := strings.TrimSpace(r.PathValue("id"))
	if err := dock.ValidateTaskID(taskID); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	var req struct {
		ConvID string `json:"convId"`
	}
	if err := decodeOptionalJSON(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	stopped, err := s.dockMgr.StopTask(r.Context(), taskID, req.ConvID)
	s.broadcast("dock")
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"stopped": stopped,
		"dock":    s.dockMgr.Snapshot(r.Context(), false),
	})
}

func (s *Server) handleDockTaskSteer(w http.ResponseWriter, r *http.Request) {
	taskID := strings.TrimSpace(r.PathValue("id"))
	if err := dock.ValidateTaskID(taskID); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	var req struct {
		ConvID  string `json:"convId"`
		Message string `json:"message"`
	}
	if err := decodeOptionalJSON(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	if err := dock.ValidateSteerMessage(req.Message); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.dockMgr.SteerTask(r.Context(), taskID, req.ConvID, req.Message); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.broadcast("dock")
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":   true,
		"dock": s.dockMgr.Snapshot(r.Context(), false),
	})
}

func (s *Server) handleDockPoolPrepare(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Dir   string `json:"dir"`
		Count int    `json:"count"`
	}
	if err := decodeOptionalJSON(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	if strings.TrimSpace(req.Dir) == "" {
		writeJSONError(w, http.StatusBadRequest, "请填写已连接的父目录路径")
		return
	}
	if req.Count < 1 {
		req.Count = 1
	}
	if req.Count > 5 {
		req.Count = 5
	}
	code, created, err := s.dockMgr.Engine().PreparePool(r.Context(), req.Dir, req.Count)
	s.broadcast("dock")
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"ok":      false,
			"code":    code,
			"error":   err.Error(),
			"created": created,
			"dock":    s.dockMgr.Snapshot(r.Context(), false),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"created": created,
		"dock":    s.dockMgr.Snapshot(r.Context(), false),
	})
}

func (s *Server) handleDockPoolReset(w http.ResponseWriter, r *http.Request) {
	cid := strings.TrimSpace(r.PathValue("cid"))
	if err := s.dockMgr.Engine().ClearSlotReservation(r.Context(), cid); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.broadcast("dock")
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":   true,
		"dock": s.dockMgr.Snapshot(r.Context(), false),
	})
}

func (s *Server) handleDockPoolRemove(w http.ResponseWriter, r *http.Request) {
	cid := strings.TrimSpace(r.PathValue("cid"))
	if err := s.dockMgr.Engine().RemovePoolSlot(r.Context(), cid); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.broadcast("dock")
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":   true,
		"dock": s.dockMgr.Snapshot(r.Context(), false),
	})
}

func (s *Server) handleDockConnectFolder(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Dir string `json:"dir"`
	}
	if err := decodeOptionalJSON(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	if strings.TrimSpace(req.Dir) == "" {
		writeJSONError(w, http.StatusBadRequest, "请填写要关联的父目录路径")
		return
	}
	code, resp := s.dockMgr.Engine().ConnectFolder(r.Context(), req.Dir)
	snap := s.dockMgr.Snapshot(r.Context(), true)
	s.broadcast("dock")
	if code != 0 || !resp.OK {
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"ok":     false,
			"code":   code,
			"error":  firstNonEmpty(resp.Error, "连接文件夹失败"),
			"result": resp,
			"dock":   snap,
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"result": resp,
		"dock":   snap,
	})
}

func (s *Server) handleDockResolveMount(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Dir string `json:"dir"`
	}
	if err := decodeOptionalJSON(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	code, resp := s.dockMgr.Engine().ResolveMount(r.Context(), req.Dir)
	if code != 0 && !resp.OK {
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"ok":     false,
			"code":   code,
			"error":  firstNonEmpty(resp.Error, "解析挂载失败"),
			"result": resp,
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     resp.OK,
		"result": resp,
	})
}

func (s *Server) handleDockResume(w http.ResponseWriter, r *http.Request) {
	if err := s.dockMgr.Engine().ClearPause(); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.broadcast("dock")
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":   true,
		"dock": s.dockMgr.Snapshot(r.Context(), false),
	})
}

func (s *Server) handleDockBuildHelper(w http.ResponseWriter, r *http.Request) {
	path, err := s.dockMgr.Engine().EnsureHelperBinary()
	if err != nil {
		writeJSONError(w, http.StatusBadGateway, err.Error())
		return
	}
	snap := s.dockMgr.Snapshot(r.Context(), true)
	s.broadcast("dock")
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"helperPath": path,
		"dock":       snap,
	})
}
