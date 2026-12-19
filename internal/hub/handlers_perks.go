// Package hub: Google AI Ultra perks vault, combined ROI, gcloud billing guard, and GEMINI_API_KEY HTTP handlers.
package hub

import (
	"math"
	"net/http"
	"strings"

	"github.com/realchendahuang/AgyMate/internal/perks"
)

func (s *Server) perksLiveInputs() perks.LiveInputs {
	cfg := s.Config()
	s.mu.RLock()
	monthUSD := s.todayRep.MonthROI.AllMonthUSD
	if monthUSD <= 0 {
		monthUSD = s.todayRep.MonthROI.MainMonthUSD
	}
	plans := make([]string, 0, len(s.snapshots))
	for _, sp := range s.snapshots {
		if strings.TrimSpace(sp.PlanName) != "" {
			plans = append(plans, sp.PlanName)
		}
		if strings.TrimSpace(sp.TierID) != "" {
			plans = append(plans, sp.TierID)
		}
	}
	s.mu.RUnlock()

	if len(plans) == 0 && s.state != nil {
		for _, acct := range s.state.AllAccountSnapshots(s.nowOrDefault()) {
			if acct.PlanName != "" {
				plans = append(plans, acct.PlanName)
			}
			if acct.TierID != "" {
				plans = append(plans, acct.TierID)
			}
		}
	}

	colabSnap := s.colabCollector.Last()

	var dockCompleted, dockRunning int
	var dockReady bool
	if s.dockMgr != nil {
		ds := s.dockMgr.Snapshot(s.backgroundCtx(), false)
		dockRunning = len(ds.RunningTasks)
		for _, t := range ds.RecentTasks {
			if t.Status == "done" {
				dockCompleted++
			}
		}
		dockReady = ds.Platform.Supported && ds.Platform.AppInstalled && ds.Platform.HelperBuilt
	}

	return perks.LiveInputs{
		AccountPlans:        plans,
		AntigravityMonthUSD: monthUSD,
		SubMonthlyOverride:  cfg.Pricing.UltraMonthlyUSD,
		Colab:               colabSnap,
		DockCompletedTasks:  dockCompleted,
		DockRunningTasks:    dockRunning,
		DockReady:           dockReady,
	}
}

func (s *Server) handlePerksGet(w http.ResponseWriter, r *http.Request) {
	inputs := s.perksLiveInputs()
	if r.URL.Query().Get("refresh") == "1" {
		snap := s.perksMgr.ProbeAll(r.Context(), inputs)
		s.broadcast("perks")
		writeJSON(w, http.StatusOK, snap)
		return
	}
	writeJSON(w, http.StatusOK, s.perksMgr.Snapshot(inputs))
}

func (s *Server) handlePerksProbe(w http.ResponseWriter, r *http.Request) {
	snap := s.perksMgr.ProbeAll(r.Context(), s.perksLiveInputs())
	s.broadcast("perks")
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":    true,
		"perks": snap,
	})
}

func (s *Server) handlePerksCheckin(w http.ResponseWriter, r *http.Request) {
	var upd perks.CheckinUpdate
	if err := decodeOptionalJSON(r, &upd); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	if err := s.perksMgr.UpdateCheckin(upd); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	snap := s.perksMgr.Snapshot(s.perksLiveInputs())
	s.broadcast("perks")
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":    true,
		"perks": snap,
	})
}

func (s *Server) handlePerksAPIKey(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Action    string `json:"action"` // save | clear
		APIKey    string `json:"apiKey"`
		VerifyNow *bool  `json:"verifyNow"`
	}
	if err := decodeOptionalJSON(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	if strings.EqualFold(strings.TrimSpace(req.Action), "clear") {
		if err := s.perksMgr.ClearSavedKey(); err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		snap := s.perksMgr.Snapshot(s.perksLiveInputs())
		s.broadcast("perks")
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":    true,
			"perks": snap,
		})
		return
	}
	verifyNow := true
	if req.VerifyNow != nil {
		verifyNow = *req.VerifyNow
	}
	st, err := s.perksMgr.SaveAndVerifyKey(r.Context(), req.APIKey, verifyNow)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	snap := s.perksMgr.Snapshot(s.perksLiveInputs())
	s.broadcast("perks")
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"apiKey": st,
		"perks":  snap,
	})
}

func (s *Server) handlePerksAPIKeyVerify(w http.ResponseWriter, r *http.Request) {
	var req struct {
		APIKey string `json:"apiKey"`
	}
	if err := decodeOptionalJSON(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	st := s.perksMgr.VerifyCurrentKey(r.Context(), req.APIKey)
	snap := s.perksMgr.Snapshot(s.perksLiveInputs())
	s.broadcast("perks")
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     st.Verified,
		"apiKey": st,
		"perks":  snap,
	})
}

func (s *Server) handlePerksBudgetCreate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		BillingAccountID string  `json:"billingAccountId"`
		ProjectID        string  `json:"projectId"`
		AmountUSD        float64 `json:"amountUsd"`
	}
	if err := decodeOptionalJSON(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	if math.IsNaN(req.AmountUSD) || math.IsInf(req.AmountUSD, 0) || req.AmountUSD < 0 {
		writeJSONError(w, http.StatusBadRequest, "amountUsd 必须为非负有限数字")
		return
	}
	if req.AmountUSD == 0 {
		snap := s.perksMgr.Snapshot(s.perksLiveInputs())
		req.AmountUSD = snap.Plan.RecommendedGuardUSD
	}
	out, audit, err := s.perksMgr.CreateBudgetGuard(r.Context(), req.BillingAccountID, req.ProjectID, req.AmountUSD)
	snap := s.perksMgr.Snapshot(s.perksLiveInputs())
	s.broadcast("perks")
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"ok":     false,
			"error":  err.Error(),
			"output": out,
			"perks":  snap,
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"output": out,
		"gcloud": audit,
		"perks":  snap,
	})
}
