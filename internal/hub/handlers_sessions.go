// Package hub: cross-instance session library export handlers.
package hub

import (
	"archive/zip"
	"bytes"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/realchendahuang/AgyMate/internal/config"
	"github.com/realchendahuang/AgyMate/internal/telemetry"
)

const maxSessionExportItems = 50

func paginateSessionHits(all []telemetry.SearchHit, offset, limit int) ([]telemetry.SearchHit, bool) {
	if offset < 0 {
		offset = 0
	}
	if limit <= 0 {
		limit = 40
	}
	hasMore := len(all) > offset+limit
	if offset >= len(all) {
		return nil, hasMore
	}
	hits := all[offset:]
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits, hasMore
}

type sessionExportItem struct {
	InstanceID string `json:"instanceId"`
	CascadeID  string `json:"cascadeId"`
}

type sessionExportRequest struct {
	Items  []sessionExportItem `json:"items"`
	Mode   string              `json:"mode"`
	Redact *bool               `json:"redact"`
	Lang   string              `json:"lang"`
}

// handleSessionsExport bundles selected sessions into a ZIP of Markdown files.
// It is strictly read-only against Antigravity databases and requires the local
// mutation token because the archive may contain sensitive conversation text.
func (s *Server) handleSessionsExport(w http.ResponseWriter, r *http.Request) {
	if !s.requireMutationAuth(w, r) {
		return
	}
	var req sessionExportRequest
	if err := decodeOptionalJSON(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	if len(req.Items) == 0 {
		writeJSONError(w, http.StatusBadRequest, "items 不能为空")
		return
	}
	if len(req.Items) > maxSessionExportItems {
		writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("一次最多导出 %d 条会话", maxSessionExportItems))
		return
	}

	cfg := s.Config()
	instList := s.cachedInstancesOrDiscover(cfg)
	mode := telemetry.NormalizeExportMode(req.Mode)
	lang := firstNonEmpty(req.Lang, config.EffectiveLanguage(cfg.Language))
	redact := true
	if req.Redact != nil {
		redact = *req.Redact
	}

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	usedNames := make(map[string]int, len(req.Items))
	var failures []string
	written := 0
	for _, item := range req.Items {
		instID := strings.TrimSpace(item.InstanceID)
		cascadeID := strings.TrimSpace(item.CascadeID)
		if instID == "" || cascadeID == "" {
			failures = append(failures, "skipped item with empty instanceId/cascadeId")
			continue
		}
		exp, err := s.store.ExportConversation(r.Context(), instList, instID, cascadeID, cfg.Pricing.Mode, telemetry.ExportOptions{
			Mode:   mode,
			Redact: redact,
			Lang:   lang,
		})
		if err != nil {
			failures = append(failures, fmt.Sprintf("%s/%s: %v", instID, cascadeID, err))
			continue
		}
		base := sanitizeFilenameToken(strings.TrimSuffix(exp.Filename, ".md"))
		name := base + ".md"
		if n := usedNames[name]; n > 0 {
			name = fmt.Sprintf("%s-%d.md", base, n+1)
		}
		usedNames[name]++
		fw, err := zw.Create(name)
		if err != nil {
			failures = append(failures, fmt.Sprintf("%s: %v", name, err))
			continue
		}
		if _, err := fw.Write([]byte(exp.Markdown)); err != nil {
			failures = append(failures, fmt.Sprintf("%s: %v", name, err))
			continue
		}
		written++
	}
	if len(failures) > 0 {
		if fw, err := zw.Create("_errors.txt"); err == nil {
			_, _ = fw.Write([]byte(strings.Join(failures, "\n") + "\n"))
		}
	}
	if err := zw.Close(); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "打包导出失败: "+err.Error())
		return
	}
	if written == 0 {
		writeJSONError(w, http.StatusNotFound, "没有可导出的会话: "+strings.Join(failures, "; "))
		return
	}

	filename := fmt.Sprintf("agymate-sessions-%s.zip", time.Now().Format("20060102-150405"))
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(buf.Bytes())
}
