// Package hub: native AgyMate Dock batch control-plane handlers.
package hub

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/realchendahuang/AgyMate/internal/dock"
)

// handleDockBatchStart starts a native batch inside the Hub process.
func (s *Server) handleDockBatchStart(w http.ResponseWriter, r *http.Request) {
	if !s.requireMutationAuth(w, r) {
		return
	}
	var spec dock.BatchSpec
	if err := decodeOptionalJSON(r, &spec); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	manifest, err := s.dockMgr.StartBatch(s.backgroundCtx(), spec)
	if err != nil {
		writeDockDispatchError(w, err)
		return
	}
	status, _ := s.dockMgr.ReadBatch(manifest.BatchID)
	s.broadcast("dock")
	writeJSON(w, http.StatusAccepted, map[string]any{
		"ok":     true,
		"batch":  manifest,
		"status": status,
	})
}

// handleDockBatchGet returns one batch; ?wait=1 blocks until it finishes.
func (s *Server) handleDockBatchGet(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSONError(w, http.StatusBadRequest, "缺少 batch ID")
		return
	}
	if err := dock.ValidateBatchID(id); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	if r.URL.Query().Get("wait") == "1" {
		timeout := 30 * time.Minute
		if raw := strings.TrimSpace(r.URL.Query().Get("timeout")); raw != "" {
			if secs, err := strconv.Atoi(raw); err == nil && secs > 0 {
				if secs > 1800 {
					secs = 1800
				}
				timeout = time.Duration(secs) * time.Second
			}
		}
		status, err := s.dockMgr.WatchBatch(r.Context(), id, timeout)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "status": status})
		return
	}
	status, err := s.dockMgr.ReadBatch(id)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "status": status})
}

// handleDockBatchList returns recent native batches, newest first.
func (s *Server) handleDockBatchList(w http.ResponseWriter, r *http.Request) {
	limit := 20
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"batches": s.dockMgr.ListBatches(limit),
	})
}

// handleDockBatchCancel cancels the remaining tasks in a native batch.
func (s *Server) handleDockBatchCancel(w http.ResponseWriter, r *http.Request) {
	if !s.requireMutationAuth(w, r) {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSONError(w, http.StatusBadRequest, "缺少 batch ID")
		return
	}
	if err := dock.ValidateBatchID(id); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	status, err := s.dockMgr.CancelBatch(r.Context(), id)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.broadcast("dock")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "status": status})
}
