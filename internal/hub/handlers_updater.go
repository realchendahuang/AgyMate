// Package hub: Antigravity.app updater diagnostics, permission repair, and pending update HTTP handlers.
package hub

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"time"

	"github.com/realchendahuang/AgyMate/internal/updater"
)

func (s *Server) diagnoseUpdater(ctx context.Context) updater.Status {
	if s.updaterDiagnoseFn != nil {
		return s.updaterDiagnoseFn(ctx, s.updaterBaseOpts)
	}
	return updater.Diagnose(ctx, s.updaterBaseOpts)
}

func (s *Server) fixUpdaterPermissions(ctx context.Context, interactive bool) (updater.ActionResult, error) {
	if s.updaterFixPermsFn != nil {
		return s.updaterFixPermsFn(ctx, s.updaterBaseOpts, interactive)
	}
	return updater.FixPermissions(ctx, s.updaterBaseOpts, interactive)
}

func (s *Server) applyUpdaterPending(ctx context.Context, opts updater.ApplyOptions) (updater.ActionResult, error) {
	if s.updaterApplyFn != nil {
		return s.updaterApplyFn(ctx, opts)
	}
	return updater.ApplyPendingUpdate(ctx, opts)
}

func updaterErrorStatusCode(err error) int {
	switch {
	case err == nil:
		return http.StatusOK
	case errors.Is(err, updater.ErrInvalidAppPath), errors.Is(err, updater.ErrInvalidUsername):
		return http.StatusBadRequest
	case errors.Is(err, updater.ErrUnsupportedPlatform):
		return http.StatusNotImplemented
	case errors.Is(err, updater.ErrAppNotInstalled), errors.Is(err, updater.ErrNoPendingUpdate):
		return http.StatusNotFound
	case errors.Is(err, updater.ErrPermissionDenied), errors.Is(err, updater.ErrAppRunning):
		return http.StatusConflict
	case errors.Is(err, updater.ErrMissingSHA512),
		errors.Is(err, updater.ErrSHA512Mismatch),
		errors.Is(err, updater.ErrCodesignFailed),
		errors.Is(err, updater.ErrZipSlip),
		errors.Is(err, updater.ErrInvalidBundle):
		return http.StatusUnprocessableEntity
	default:
		return http.StatusInternalServerError
	}
}

func (s *Server) handleUpdaterStatus(w http.ResponseWriter, r *http.Request) {
	st := s.diagnoseUpdater(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"updater": st,
	})
}

func (s *Server) handleUpdaterFixPermissions(w http.ResponseWriter, r *http.Request) {
	if !s.requireMutationAuth(w, r) {
		return
	}
	var req struct {
		Async       bool  `json:"async"`
		Interactive *bool `json:"interactive"`
	}
	if err := decodeOptionalJSON(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	interactive := true
	if req.Interactive != nil {
		interactive = *req.Interactive
	}

	s.runUpdater(w, r, req.Async, "fix_permissions", func(ctx context.Context) (updater.ActionResult, error) {
		return s.fixUpdaterPermissions(ctx, interactive)
	})
}

func (s *Server) handleUpdaterApply(w http.ResponseWriter, r *http.Request) {
	if !s.requireMutationAuth(w, r) {
		return
	}
	var req struct {
		Async                bool  `json:"async"`
		DryRun               *bool `json:"dryRun"`
		QuitRunning          *bool `json:"quitRunning"`
		Relaunch             *bool `json:"relaunch"`
		AllowPrivilegePrompt *bool `json:"allowPrivilegePrompt"`
		Force                *bool `json:"force"`
	}
	if err := decodeOptionalJSON(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}

	opts := updater.ApplyOptions{
		Options:              s.updaterBaseOpts,
		DryRun:               false,
		QuitRunning:          true,
		Relaunch:             true,
		AllowPrivilegePrompt: true,
		Force:                false,
	}
	if req.DryRun != nil {
		opts.DryRun = *req.DryRun
	}
	if req.QuitRunning != nil {
		opts.QuitRunning = *req.QuitRunning
	}
	if req.Relaunch != nil {
		opts.Relaunch = *req.Relaunch
	}
	if req.AllowPrivilegePrompt != nil {
		opts.AllowPrivilegePrompt = *req.AllowPrivilegePrompt
	}
	if req.Force != nil {
		opts.Force = *req.Force
	}

	s.runUpdater(w, r, req.Async, "apply_update", func(ctx context.Context) (updater.ActionResult, error) {
		return s.applyUpdaterPending(ctx, opts)
	})
}

// Keep one job, so progress checks never re-hash the pending archive.
type updateJob struct {
	ID      string                `json:"id"`
	Action  string                `json:"action"`
	Running bool                  `json:"running"`
	Result  *updater.ActionResult `json:"result,omitempty"`
	Error   string                `json:"error,omitempty"`
}

func (s *Server) handleUpdaterJob(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	s.updaterMu.Lock()
	job := s.updaterJob
	s.updaterMu.Unlock()
	if job.ID == "" || job.ID != r.URL.Query().Get("id") {
		writeJSONError(w, http.StatusNotFound, "更新任务已结束或服务已重启，请重新检测版本")
		return
	}
	writeJSON(w, http.StatusOK, job)
}

func (s *Server) runUpdater(w http.ResponseWriter, r *http.Request, async bool, action string, run func(context.Context) (updater.ActionResult, error)) {
	s.updaterMu.Lock()
	if s.updaterJob.Running {
		s.updaterMu.Unlock()
		writeJSONError(w, http.StatusConflict, "已有更新或修复任务正在运行，请稍后重新检测")
		return
	}
	started := time.Now()
	job := updateJob{ID: fmt.Sprint(started.UnixNano()), Action: action, Running: true}
	s.updaterJob = job
	s.updaterMu.Unlock()

	execute := func(parent context.Context) (updater.ActionResult, error) {
		ctx, cancel := context.WithTimeout(parent, 2*time.Minute)
		defer cancel()
		res, err := run(ctx)
		done := updateJob{ID: job.ID, Action: action, Result: &res}
		if err != nil {
			done.Error = err.Error()
		}
		s.updaterMu.Lock()
		s.updaterJob = done
		s.updaterMu.Unlock()
		log.Printf("updater id=%s action=%s status=%d changed=%t elapsed=%s", job.ID, action, updaterErrorStatusCode(err), res.Changed, time.Since(started).Round(time.Millisecond))
		s.broadcast("overview")
		return res, err
	}
	if async {
		go execute(s.backgroundCtx())
		writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "job": job})
		return
	}
	res, err := execute(r.Context())
	fresh := res.Status
	if fresh == nil || err != nil {
		st := s.diagnoseUpdater(r.Context())
		fresh = &st
	}
	payload := map[string]any{"ok": err == nil && res.OK, "result": res, "updater": fresh}
	if err != nil {
		payload["error"] = err.Error()
	}
	writeJSON(w, updaterErrorStatusCode(err), payload)
}
