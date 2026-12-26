// Package hub: Pure Go GeminiDock background subagent HTTP API handlers and alert bridge.
package hub

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/realchendahuang/AgyMate/internal/config"
	"github.com/realchendahuang/AgyMate/internal/dock"
	"github.com/realchendahuang/AgyMate/internal/notify"
)

func dockEngineConfigFromApp(cfg config.Config, onEvent func(dock.Event)) dock.EngineConfig {
	autoRestart := cfg.Dock.AutoRestart
	return dock.EngineConfig{
		StateDir:        cfg.Dock.StateDir,
		ParentRoots:     cfg.Dock.ParentRoots,
		MaxIdlePerMount: cfg.Dock.MaxIdlePerMount,
		AutoRestart:     &autoRestart,
		OnEvent:         onEvent,
	}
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
	snap := s.dockMgr.Snapshot(r.Context(), refresh)
	if refresh {
		s.broadcast("dock")
	}
	writeJSON(w, http.StatusOK, snap)
}

func (s *Server) handleGeminiDockFleet(w http.ResponseWriter, r *http.Request) {
	if s.fleetCollector == nil {
		s.fleetCollector = dock.NewFleetCollector("")
	}
	refresh := r.URL.Query().Get("refresh") == "1"
	limit := 15
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	legacy := s.fleetCollector.Collect(refresh, limit)
	native := dock.NativeSnapshotToFleet(s.dockMgr.Snapshot(r.Context(), false), time.Now())
	snap := dock.MergeFleetSnapshots(native, legacy)
	if refresh {
		s.broadcast("dock")
	}
	writeJSON(w, http.StatusOK, snap)
}

func (s *Server) handleDockTaskDetail(w http.ResponseWriter, r *http.Request) {
	taskID := strings.TrimSpace(r.PathValue("id"))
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
	}
	if err := decodeOptionalJSON(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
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
		ManagedByHub:    true,
	})
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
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
	var req struct {
		ConvID  string `json:"convId"`
		Message string `json:"message"`
	}
	if err := decodeOptionalJSON(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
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
