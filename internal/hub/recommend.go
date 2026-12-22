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
	InstanceID          string  `json:"instanceId"`
	Email               string  `json:"email,omitempty"`
	Tier                string  `json:"tier,omitempty"`
	RemainingPct        float64 `json:"remainingPct"`
	ResetIn             string  `json:"resetIn,omitempty"`
	WindowName          string  `json:"windowName,omitempty"`
	MinutesUntilEmpty   int     `json:"minutesUntilEmpty,omitempty"`
	ExhaustsBeforeReset bool    `json:"exhaustsBeforeReset,omitempty"`
	StandbyReady        bool    `json:"standbyReady,omitempty"`
	Running             bool    `json:"running"`
	Eligible            bool    `json:"eligible"`
	SkipReason          string  `json:"skipReason,omitempty"`
}

// QuotaRecommendation represents a read-only, compliant instance recommendation
// based strictly on live health and remaining quota headroom.
type QuotaRecommendation struct {
	OK                bool             `json:"ok"`
	Pool              string           `json:"pool"`
	InstanceID        string           `json:"instanceId,omitempty"`
	Email             string           `json:"email,omitempty"`
	Tier              string           `json:"tier,omitempty"`
	RemainingPct      float64          `json:"remainingPct"`
	ResetIn           string           `json:"resetIn,omitempty"`
	WindowName        string           `json:"windowName,omitempty"`
	Reason            string           `json:"reason"`
	Candidates        []QuotaCandidate `json:"candidates,omitempty"`
	StandbyCandidates []QuotaCandidate `json:"standbyCandidates,omitempty"`
}

// RecommendCandidate and RecommendResponse are cross-package aliases for QuotaCandidate / QuotaRecommendation.
type RecommendCandidate = QuotaCandidate
type RecommendResponse = QuotaRecommendation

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
				cand.MinutesUntilEmpty = bucket.MinutesUntilEmpty
				cand.ExhaustsBeforeReset = bucket.ExhaustsBeforeReset
				eligible = append(eligible, scored{cand: cand, active: iv.ActiveSessions})
			}
		}
		cands = append(cands, cand)
	}

	standby := collectStandbyCandidates(ov, normPool)

	if len(eligible) == 0 {
		reason := "没有健康且带有目标池实时配额的在线实例"
		if len(standby) > 0 {
			reason = fmt.Sprintf("暂无在线可用实例，但有 %d 个离线账号已满额回血待命（可启动 %s）", len(standby), standby[0].InstanceID)
		}
		return QuotaRecommendation{
			OK:                false,
			Pool:              normPool,
			Reason:            reason,
			Candidates:        cands,
			StandbyCandidates: standby,
		}
	}

	sort.SliceStable(eligible, func(i, j int) bool {
		ci, cj := eligible[i].cand, eligible[j].cand
		diff := ci.RemainingPct - cj.RemainingPct
		if diff < 0 {
			diff = -diff
		}
		// When headroom is close (<= 10%), prefer an instance that won't exhaust before reset
		// and has a longer estimated burn runway.
		if diff <= 10.0 {
			if ci.ExhaustsBeforeReset != cj.ExhaustsBeforeReset {
				return !ci.ExhaustsBeforeReset
			}
			if ci.MinutesUntilEmpty > 0 && cj.MinutesUntilEmpty > 0 && ci.MinutesUntilEmpty != cj.MinutesUntilEmpty {
				return ci.MinutesUntilEmpty > cj.MinutesUntilEmpty
			}
		}
		if ci.RemainingPct != cj.RemainingPct {
			return ci.RemainingPct > cj.RemainingPct
		}
		if eligible[i].active != eligible[j].active {
			return eligible[i].active < eligible[j].active
		}
		return ci.InstanceID < cj.InstanceID
	})

	best := eligible[0].cand
	reason := fmt.Sprintf("在线健康且 %s 余量最高 (%.1f%%)", best.WindowName, best.RemainingPct)
	if best.ResetIn != "" {
		reason += fmt.Sprintf("，%s 后重置", best.ResetIn)
	}
	return QuotaRecommendation{
		OK:                true,
		Pool:              normPool,
		InstanceID:        best.InstanceID,
		Email:             best.Email,
		Tier:              best.Tier,
		RemainingPct:      best.RemainingPct,
		ResetIn:           best.ResetIn,
		WindowName:        best.WindowName,
		Reason:            reason,
		Candidates:        cands,
		StandbyCandidates: standby,
	}
}

func collectStandbyCandidates(ov OverviewPayload, normPool string) []QuotaCandidate {
	if len(ov.Accounts) == 0 {
		return nil
	}
	var standby []QuotaCandidate
	seen := make(map[string]bool)
	for _, acct := range ov.Accounts {
		if acct.OnlineCount > 0 || !acct.CachedQuota || len(acct.Buckets) == 0 {
			continue
		}
		bucket, ok := selectRecommendBucket(acct.Buckets, normPool)
		if !ok || bucket.RemainingPct < 99.9 {
			continue
		}
		var chosen *InstanceView
		for i := range acct.Instances {
			iv := &acct.Instances[i]
			if iv.Running || iv.AccountMismatch != "" {
				continue
			}
			if chosen == nil || (!iv.ReadOnlyLifecycle && chosen.ReadOnlyLifecycle) {
				chosen = iv
			}
		}
		if chosen == nil || seen[chosen.ID] {
			continue
		}
		seen[chosen.ID] = true
		standby = append(standby, QuotaCandidate{
			InstanceID:   chosen.ID,
			Email:        firstNonEmpty(strings.TrimSpace(acct.Email), strings.TrimSpace(chosen.Account)),
			Tier:         firstNonEmpty(acct.PlanName, acct.TierID),
			RemainingPct: bucket.RemainingPct,
			ResetIn:      cdp.FormatResetCountdown(bucket.ResetUnix),
			WindowName:   rpc.FormatBucketDisplayName(bucket.GroupName, bucket.DisplayName, bucket.Window, bucket.BucketID),
			StandbyReady: true,
			Running:      false,
			Eligible:     false,
			SkipReason:   "standby_ready",
		})
	}
	sort.SliceStable(standby, func(i, j int) bool {
		if standby[i].RemainingPct != standby[j].RemainingPct {
			return standby[i].RemainingPct > standby[j].RemainingPct
		}
		return standby[i].InstanceID < standby[j].InstanceID
	})
	return standby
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
