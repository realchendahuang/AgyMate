// Package hub: Antigravity.app updater diagnostics, permission repair, and pending update HTTP handlers.
package hub

import (
	"context"
	"errors"
	"net/http"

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
	if interactive {
		return updater.LaunchTerminalUpdater(ctx, s.updaterBaseOpts, false)
	}
	return updater.FixPermissions(ctx, s.updaterBaseOpts, false)
}

func (s *Server) applyUpdaterPending(ctx context.Context, opts updater.ApplyOptions) (updater.ActionResult, error) {
	if s.updaterApplyFn != nil {
		return s.updaterApplyFn(ctx, opts)
	}
	if !opts.DryRun && opts.AllowPrivilegePrompt {
		st := updater.Diagnose(ctx, opts.Options)
		if st.OwnershipMismatch {
			return updater.LaunchTerminalUpdater(ctx, opts.Options, true)
		}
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

	res, err := s.fixUpdaterPermissions(r.Context(), interactive)
	fresh := s.diagnoseUpdater(r.Context())
	s.broadcast("overview")

	payload := map[string]any{
		"ok":      res.OK,
		"result":  res,
		"updater": fresh,
	}
	if err != nil {
		payload["error"] = err.Error()
		writeJSON(w, updaterErrorStatusCode(err), payload)
		return
	}
	writeJSON(w, http.StatusOK, payload)
}

func (s *Server) handleUpdaterApply(w http.ResponseWriter, r *http.Request) {
	if !s.requireMutationAuth(w, r) {
		return
	}
	var req struct {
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

	res, err := s.applyUpdaterPending(r.Context(), opts)
	fresh := s.diagnoseUpdater(r.Context())
	s.broadcast("overview")

	payload := map[string]any{
		"ok":      res.OK,
		"result":  res,
		"updater": fresh,
	}
	if err != nil {
		payload["error"] = err.Error()
		writeJSON(w, updaterErrorStatusCode(err), payload)
		return
	}
	writeJSON(w, http.StatusOK, payload)
}
