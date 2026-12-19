package hub

import (
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/realchendahuang/AgyMate/internal/cdp"
	"github.com/realchendahuang/AgyMate/internal/rpc"
)

// QuotaCandidate describes one instance evaluated by RecommendBestInstance.
type QuotaCandidate struct {
	InstanceID   string  `json:"instanceId"`
	Email        string  `json:"email,omitempty"`
	Tier         string  `json:"tier,omitempty"`
	RemainingPct float64 `json:"remainingPct"`
	ResetIn      string  `json:"resetIn,omitempty"`
	WindowName   string  `json:"windowName,omitempty"`
	Running      bool    `json:"running"`
	Eligible     bool    `json:"eligible"`
	SkipReason   string  `json:"skipReason,omitempty"`
}

// QuotaRecommendation represents a read-only, compliant instance recommendation
// based strictly on live health and remaining quota headroom.
type QuotaRecommendation struct {
	OK           bool             `json:"ok"`
	Pool         string           `json:"pool"`
	InstanceID   string           `json:"instanceId,omitempty"`
	Email        string           `json:"email,omitempty"`
	Tier         string           `json:"tier,omitempty"`
	RemainingPct float64          `json:"remainingPct"`
	ResetIn      string           `json:"resetIn,omitempty"`
	WindowName   string           `json:"windowName,omitempty"`
	Reason       string           `json:"reason"`
	Candidates   []QuotaCandidate `json:"candidates,omitempty"`
}

// NormalizeRecommendPool normalizes pool filter values for quota recommendations.
func NormalizeRecommendPool(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "auto", "all":
		return "auto", nil
	case "gemini":
		return "gemini", nil
	case "claude", "3p":
		return "claude", nil
	default:
		return "", fmt.Errorf("invalid pool %q (expected auto|gemini|claude)", raw)
	}
}

// RecommendBestInstance selects the healthiest running instance with the highest
// remaining quota for the requested pool ("auto" | "gemini" | "claude").
func RecommendBestInstance(ov OverviewPayload, pool string) QuotaRecommendation {
	normPool, err := NormalizeRecommendPool(pool)
	if err != nil {
		return QuotaRecommendation{
			OK:     false,
			Pool:   strings.TrimSpace(pool),
			Reason: err.Error(),
		}
	}

	type scored struct {
		cand   QuotaCandidate
		active int
	}
	var eligible []scored
	cands := make([]QuotaCandidate, 0, len(ov.Instances))

	for _, iv := range ov.Instances {
		cand := QuotaCandidate{
			InstanceID: iv.ID,
			Email:      strings.TrimSpace(iv.Account),
			Running:    iv.Running,
		}
		if iv.Snapshot != nil {
			if cand.Email == "" {
				cand.Email = strings.TrimSpace(iv.Snapshot.Email)
			}
			cand.Tier = firstNonEmpty(iv.Snapshot.PlanName, iv.Snapshot.TierID)
		}

		switch {
		case !iv.Running:
			cand.SkipReason = "offline"
		case iv.AccountMismatch != "":
			cand.SkipReason = "account_mismatch"
		case iv.Snapshot == nil:
			cand.SkipReason = "no_snapshot"
		case strings.TrimSpace(iv.Snapshot.Error) != "":
			cand.SkipReason = "snapshot_error"
		default:
			bucket, ok := selectRecommendBucket(iv.Snapshot.Buckets, normPool)
			if !ok {
				cand.SkipReason = "no_matching_bucket"
			} else {
				cand.Eligible = true
				cand.RemainingPct = bucket.RemainingPct
				cand.WindowName = rpc.FormatBucketDisplayName(bucket.GroupName, bucket.DisplayName, bucket.Window, bucket.BucketID)
				cand.ResetIn = cdp.FormatResetCountdown(bucket.ResetUnix)
				eligible = append(eligible, scored{cand: cand, active: iv.ActiveSessions})
			}
		}
		cands = append(cands, cand)
	}

	if len(eligible) == 0 {
		return QuotaRecommendation{
			OK:         false,
			Pool:       normPool,
			Reason:     "没有健康且带有目标池实时配额的在线实例",
			Candidates: cands,
		}
	}

	sort.SliceStable(eligible, func(i, j int) bool {
		if eligible[i].cand.RemainingPct != eligible[j].cand.RemainingPct {
			return eligible[i].cand.RemainingPct > eligible[j].cand.RemainingPct
		}
		if eligible[i].active != eligible[j].active {
			return eligible[i].active < eligible[j].active
		}
		return eligible[i].cand.InstanceID < eligible[j].cand.InstanceID
	})

	best := eligible[0].cand
	reason := fmt.Sprintf("在线健康且 %s 余量最高 (%.1f%%)", best.WindowName, best.RemainingPct)
	if best.ResetIn != "" {
		reason += fmt.Sprintf("，%s 后重置", best.ResetIn)
	}
	return QuotaRecommendation{
		OK:           true,
		Pool:         normPool,
		InstanceID:   best.InstanceID,
		Email:        best.Email,
		Tier:         best.Tier,
		RemainingPct: best.RemainingPct,
		ResetIn:      best.ResetIn,
		WindowName:   best.WindowName,
		Reason:       reason,
		Candidates:   cands,
	}
}

func selectRecommendBucket(buckets []rpc.QuotaBucket, pool string) (rpc.QuotaBucket, bool) {
	var best rpc.QuotaBucket
	var found bool
	var best5h rpc.QuotaBucket
	var found5h bool

	for _, b := range buckets {
		if b.Disabled {
			continue
		}
		grp := strings.ToLower(rpc.LocalizeBucketGroup(b.GroupName, b.DisplayName, b.BucketID) + " " + b.DisplayName + " " + b.BucketID)
		match := false
		switch pool {
		case "gemini":
			match = strings.Contains(grp, "gemini")
		case "claude":
			match = strings.Contains(grp, "claude") || strings.Contains(grp, "3p") || strings.Contains(grp, "gpt")
		default:
			match = true
		}
		if !match {
			continue
		}
		// Pick the tightest active bucket within each instance so a depleted 5h bucket
		// is never masked by a full weekly bucket.
		if !found || b.RemainingPct < best.RemainingPct {
			best = b
			found = true
		}
		_, _, canonWin := rpc.LocalizeQuotaWindow(b.Window, b.DisplayName, b.BucketID)
		if canonWin == "5h" {
			if !found5h || b.RemainingPct < best5h.RemainingPct {
				best5h = b
				found5h = true
			}
		}
	}
	if pool != "auto" && found5h {
		return best5h, true
	}
	return best, found
}

func (s *Server) handleQuotaRecommend(w http.ResponseWriter, r *http.Request) {
	rawPool := r.URL.Query().Get("pool")
	normPool, err := NormalizeRecommendPool(rawPool)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	ov := s.BuildOverview()
	rec := RecommendBestInstance(ov, normPool)
	writeJSON(w, http.StatusOK, rec)
}
