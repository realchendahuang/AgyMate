// Package hub: GeminiDock CLI control plane, Guardian/GC/Nightshift handlers,
// read-only conversation ledger, and local Skills visibility scanner.
package hub

import (
	"bufio"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/realchendahuang/AgyMate/internal/config"
	"github.com/realchendahuang/AgyMate/internal/dock"
)

const (
	defaultConversationLedgerLimit = 50
	maxConversationLedgerLimit     = 200
	maxResultPreviewBytes          = 300
)

// ConversationLedgerItem represents one read-only entry from GeminiDock's conv_ledger.jsonl.
type ConversationLedgerItem struct {
	ConvID            string `json:"convId"`
	TaskID            string `json:"taskId"`
	Dir               string `json:"dir"`
	CreatedAt         string `json:"createdAt"`
	FinishedAt        string `json:"finishedAt"`
	Status            string `json:"status"`
	Model             string `json:"model"`
	OwnedByGeminiDock bool   `json:"ownedByGeminiDock"`
	ResultPreview     string `json:"resultPreview,omitempty"`
}

// LocalSkillItem represents one aggregated skill entry across ~/.gemini/config/skills and ~/.agents/skills.
type LocalSkillItem struct {
	Name                  string `json:"name"`
	VisibleInGeminiApp    bool   `json:"visibleInGeminiApp"`
	InAgentsDir           bool   `json:"inAgentsDir"`
	IsolatedAntiRecursion bool   `json:"isolatedAntiRecursion"`
	Path                  string `json:"path"`
	TargetPath            string `json:"targetPath,omitempty"`
}

func (s *Server) getFleetCollector() *dock.FleetCollector {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fleetCollector == nil {
		s.fleetCollector = dock.NewFleetCollector("")
	}
	return s.fleetCollector
}

func (s *Server) handleGeminiDockGuardianGet(w http.ResponseWriter, r *http.Request) {
	snap := dock.GuardianStatusSnapshot()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"guardian": snap,
		"cli":      nil,
	})
}

func (s *Server) handleGeminiDockGuardianInstall(w http.ResponseWriter, r *http.Request) {
	if !s.requireMutationAuth(w, r) {
		return
	}
	var req struct {
		DryRun bool `json:"dryRun"`
	}
	if err := decodeOptionalJSON(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	if req.DryRun {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": map[string]any{"ok": true, "command": "guardian.install", "stdout": "dry-run"}})
		return
	}
	path, err := dock.InstallGuardianLaunchAgent("4s", "managed")
	s.broadcast("dock")
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": map[string]any{"ok": true, "command": "guardian.install", "stdout": path}, "guardian": dock.GuardianStatusSnapshot()})
}

func (s *Server) handleGeminiDockGuardianUninstall(w http.ResponseWriter, r *http.Request) {
	if !s.requireMutationAuth(w, r) {
		return
	}
	var req struct {
		DryRun bool `json:"dryRun"`
	}
	if err := decodeOptionalJSON(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	if req.DryRun {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": map[string]any{"ok": true, "command": "guardian.uninstall", "stdout": "dry-run"}})
		return
	}
	err := dock.UninstallGuardianLaunchAgent()
	s.broadcast("dock")
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": map[string]any{"ok": true, "command": "guardian.uninstall"}, "guardian": dock.GuardianStatusSnapshot()})
}

func (s *Server) handleGeminiDockGuardianMode(w http.ResponseWriter, r *http.Request) {
	if !s.requireMutationAuth(w, r) {
		return
	}
	var req struct {
		Mode string `json:"mode"`
	}
	if err := decodeOptionalJSON(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	mode := strings.TrimSpace(req.Mode)
	if err := dock.ValidateGuardianMode(mode); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	path, err := dock.SetGuardianMode(mode)
	s.broadcast("dock")
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": map[string]any{"ok": true, "command": "guardian.mode", "stdout": path}, "guardian": dock.GuardianStatusSnapshot()})
}

func (s *Server) handleGeminiDockGuardianApproveAll(w http.ResponseWriter, r *http.Request) {
	if !s.requireMutationAuth(w, r) {
		return
	}
	var req struct {
		DryRun bool `json:"dryRun"`
	}
	if err := decodeOptionalJSON(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	data, err := s.dockMgr.Engine().ApproveAll(r.Context(), "managed", "", req.DryRun)
	s.broadcast("dock")
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": data, "guardian": dock.GuardianStatusSnapshot()})
}

func (s *Server) handleGeminiDockGC(w http.ResponseWriter, r *http.Request) {
	if !s.requireMutationAuth(w, r) {
		return
	}
	var req struct {
		MaxAgeHours *int `json:"maxAgeHours"`
		Keep        *int `json:"keep"`
		DryRun      bool `json:"dryRun"`
	}
	if err := decodeOptionalJSON(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	maxAgeHours := 6
	if req.MaxAgeHours != nil {
		maxAgeHours = *req.MaxAgeHours
	}
	keep := 15
	if req.Keep != nil {
		keep = *req.Keep
	}
	if maxAgeHours < 0 || keep < 0 {
		writeJSONError(w, http.StatusBadRequest, "maxAgeHours and keep must be >= 0")
		return
	}
	res, err := s.dockMgr.Engine().GC(dock.GCOptions{MaxAgeHours: maxAgeHours, Keep: keep, DryRun: req.DryRun})
	s.broadcast("dock")
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": res})
}

func (s *Server) handleGeminiDockNightshiftRecipes(w http.ResponseWriter, r *http.Request) {
	recipes := map[string]any{}
	for _, r := range dock.NightshiftRecipes {
		recipes[r.Name] = r
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"recipes": recipes,
	})
}

func (s *Server) handleGeminiDockNightshiftRun(w http.ResponseWriter, r *http.Request) {
	if !s.requireMutationAuth(w, r) {
		return
	}
	var req struct {
		Recipe string `json:"recipe"`
		DryRun bool   `json:"dryRun"`
	}
	if err := decodeOptionalJSON(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	recipe := strings.TrimSpace(req.Recipe)
	if err := dock.ValidateRecipe(recipe); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	res, err := s.dockMgr.RunNightshift(r.Context(), dock.NightshiftOptions{Recipe: recipe, DryRun: req.DryRun})
	s.broadcast("dock")
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error(), "result": res})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": res})
}

func (s *Server) handleGeminiDockTaskCancel(w http.ResponseWriter, r *http.Request) {
	if !s.requireMutationAuth(w, r) {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if err := dock.ValidateTaskID(id); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	// Native AgyMate Dock tasks are cancelled in-process; legacy GeminiDock
	// tasks still fall back to the CLI bridge during the migration window.
	if _, ok := s.dockMgr.FindTask(id); ok {
		stopped, err := s.dockMgr.StopTask(r.Context(), id, "")
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.broadcast("dock")
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":      true,
			"stopped": stopped,
			"result":  dock.CLIActionResult{OK: true, Command: "dock.cancel"},
			"dock":    s.dockMgr.Snapshot(r.Context(), false),
		})
		return
	}
	writeJSONError(w, http.StatusNotFound, "任务不在原生 Dock 状态中；legacy 任务请先执行 agymate dock migrate-legacy")
}

func (s *Server) handleGeminiDockTaskSteer(w http.ResponseWriter, r *http.Request) {
	if !s.requireMutationAuth(w, r) {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if err := dock.ValidateTaskID(id); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	var req struct {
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
	if _, ok := s.dockMgr.FindTask(id); ok {
		if err := s.dockMgr.SteerTask(r.Context(), id, "", req.Message); err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.broadcast("dock")
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":     true,
			"result": dock.CLIActionResult{OK: true, Command: "dock.steer"},
			"dock":   s.dockMgr.Snapshot(r.Context(), false),
		})
		return
	}
	writeJSONError(w, http.StatusNotFound, "任务不在原生 Dock 状态中；legacy 任务请先执行 agymate dock migrate-legacy")
}

type rawConvLedgerLine struct {
	ConvID                 string `json:"conv_id"`
	ConvIDCamel            string `json:"convId"`
	TaskID                 string `json:"task_id"`
	TaskIDCamel            string `json:"taskId"`
	Dir                    string `json:"dir"`
	CreatedAt              string `json:"created_at"`
	CreatedAtCamel         string `json:"createdAt"`
	FinishedAt             string `json:"finished_at"`
	FinishedAtCamel        string `json:"finishedAt"`
	Status                 string `json:"status"`
	Model                  string `json:"model"`
	ActualModel            string `json:"actual_model"`
	ModelTier              string `json:"model_tier"`
	OwnedByGeminiDock      *bool  `json:"owned_by_geminidock"`
	OwnedByGeminiDockCamel *bool  `json:"ownedByGeminiDock"`
}

func (s *Server) handleGeminiDockConversations(w http.ResponseWriter, r *http.Request) {
	limit := defaultConversationLedgerLimit
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			if n > maxConversationLedgerLimit {
				n = maxConversationLedgerLimit
			}
			limit = n
		}
	}

	stateDir := dock.ResolveFleetStateDir("")
	if s.fleetCollector != nil {
		snap := s.fleetCollector.Collect(false, 1)
		if strings.TrimSpace(snap.StateDir) != "" {
			stateDir = snap.StateDir
		}
	}

	items, total := readConversationLedger(filepath.Join(stateDir, "conv_ledger.jsonl"), limit)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"total":         total,
		"conversations": items,
	})
}

func readConversationLedger(path string, limit int) ([]ConversationLedgerItem, int) {
	f, err := os.Open(path)
	if err != nil {
		return []ConversationLedgerItem{}, 0
	}
	defer f.Close()

	var all []ConversationLedgerItem
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 2*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var raw rawConvLedgerLine
		if err := json.Unmarshal([]byte(line), &raw); err != nil {
			continue
		}
		convID := firstNonEmpty(raw.ConvID, raw.ConvIDCamel)
		taskID := firstNonEmpty(raw.TaskID, raw.TaskIDCamel)
		if convID == "" && taskID == "" {
			continue
		}
		owned := true
		if raw.OwnedByGeminiDock != nil {
			owned = *raw.OwnedByGeminiDock
		} else if raw.OwnedByGeminiDockCamel != nil {
			owned = *raw.OwnedByGeminiDockCamel
		}
		dir := strings.TrimSpace(raw.Dir)
		item := ConversationLedgerItem{
			ConvID:            convID,
			TaskID:            taskID,
			Dir:               dir,
			CreatedAt:         firstNonEmpty(raw.CreatedAt, raw.CreatedAtCamel),
			FinishedAt:        firstNonEmpty(raw.FinishedAt, raw.FinishedAtCamel),
			Status:            strings.TrimSpace(raw.Status),
			Model:             firstNonEmpty(raw.Model, raw.ActualModel, raw.ModelTier),
			OwnedByGeminiDock: owned,
		}
		all = append(all, item)
	}

	total := len(all)
	if total == 0 {
		return []ConversationLedgerItem{}, 0
	}
	if limit <= 0 {
		limit = defaultConversationLedgerLimit
	}
	count := total
	if count > limit {
		count = limit
	}
	out := make([]ConversationLedgerItem, 0, count)
	for i := total - 1; i >= 0 && len(out) < count; i-- {
		it := all[i]
		if it.Dir != "" && it.TaskID != "" {
			it.ResultPreview = readSafeResultPreview(it.Dir, it.TaskID, maxResultPreviewBytes)
		}
		out = append(out, it)
	}
	return out, total
}

// readSafeResultPreview reads up to maxBytes of <dir>/.gemini-task/<taskID>/result.md,
// strictly rejecting path traversal, relative dirs, and symlink escapes.
func readSafeResultPreview(dir, taskID string, maxBytes int) string {
	dir = strings.TrimSpace(dir)
	taskID = strings.TrimSpace(taskID)
	if dir == "" || taskID == "" {
		return ""
	}
	if err := dock.ValidateTaskID(taskID); err != nil {
		return ""
	}
	if strings.ContainsAny(taskID, `/\`) || strings.Contains(taskID, "..") {
		return ""
	}
	cleanDir := filepath.Clean(dir)
	if !filepath.IsAbs(cleanDir) {
		return ""
	}

	baseDir := filepath.Join(cleanDir, ".gemini-task")
	targetPath := filepath.Join(baseDir, taskID, "result.md")

	rel, err := filepath.Rel(baseDir, targetPath)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
		return ""
	}

	resolvedBase, err := filepath.EvalSymlinks(baseDir)
	if err != nil {
		return ""
	}
	resolvedTarget, err := filepath.EvalSymlinks(targetPath)
	if err != nil {
		return ""
	}
	resolvedRel, err := filepath.Rel(resolvedBase, resolvedTarget)
	if err != nil || resolvedRel == "." || strings.HasPrefix(resolvedRel, "..") || filepath.IsAbs(resolvedRel) {
		return ""
	}

	fi, err := os.Stat(resolvedTarget)
	if err != nil || fi.IsDir() {
		return ""
	}
	f, err := os.Open(resolvedTarget)
	if err != nil {
		return ""
	}
	defer f.Close()

	buf, err := io.ReadAll(io.LimitReader(f, int64(maxBytes)))
	if err != nil || len(buf) == 0 {
		return ""
	}
	// Trim any trailing incomplete UTF-8 multi-byte sequence caused by the byte cap.
	for len(buf) > 0 && !utf8.Valid(buf) {
		buf = buf[:len(buf)-1]
	}
	return strings.TrimSpace(string(buf))
}

func (s *Server) resolveSkillsDirs() (geminiDir, agentsDir string) {
	geminiDir = strings.TrimSpace(s.geminiSkillsDir)
	if geminiDir == "" {
		geminiDir = strings.TrimSpace(os.Getenv("AGYMATE_GEMINI_SKILLS_DIR"))
	}
	agentsDir = strings.TrimSpace(s.agentsSkillsDir)
	if agentsDir == "" {
		agentsDir = strings.TrimSpace(os.Getenv("AGYMATE_AGENTS_SKILLS_DIR"))
	}
	if geminiDir == "" || agentsDir == "" {
		home := config.HostHomeDir()
		if home != "" {
			if geminiDir == "" {
				geminiDir = filepath.Join(home, ".gemini", "config", "skills")
			}
			if agentsDir == "" {
				agentsDir = filepath.Join(home, ".agents", "skills")
			}
		}
	}
	return config.ExpandPath(geminiDir), config.ExpandPath(agentsDir)
}

func isAntiRecursionSkillName(name string) bool {
	low := strings.ToLower(strings.TrimSpace(name))
	if low == "" {
		return false
	}
	switch low {
	case "gemini-app", "gswarm", "geminidock", "gemini-dock":
		return true
	}
	for _, prefix := range []string{"gemini-app-", "gswarm-", "geminidock-"} {
		if strings.HasPrefix(low, prefix) {
			return true
		}
	}
	return false
}

func scanSkillDir(dir string) map[string]struct {
	path       string
	targetPath string
} {
	out := make(map[string]struct {
		path       string
		targetPath string
	})
	if strings.TrimSpace(dir) == "" {
		return out
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return out
	}
	for _, ent := range entries {
		name := ent.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		fullPath := filepath.Join(dir, name)
		lstat, err := os.Lstat(fullPath)
		if err != nil {
			continue
		}
		isLink := lstat.Mode()&os.ModeSymlink != 0
		target := ""
		if isLink {
			if resolved, rerr := filepath.EvalSymlinks(fullPath); rerr == nil {
				target = resolved
			} else if rawLink, lerr := os.Readlink(fullPath); lerr == nil {
				target = rawLink
			}
		} else if !lstat.IsDir() {
			// Skip non-directory regular files (e.g. README.md, .DS_Store).
			continue
		}
		out[name] = struct {
			path       string
			targetPath string
		}{
			path:       fullPath,
			targetPath: target,
		}
	}
	return out
}

func (s *Server) handleGeminiDockSkills(w http.ResponseWriter, r *http.Request) {
	geminiDir, agentsDir := s.resolveSkillsDirs()
	geminiMap := scanSkillDir(geminiDir)
	agentsMap := scanSkillDir(agentsDir)

	namesSet := make(map[string]struct{}, len(geminiMap)+len(agentsMap))
	for n := range geminiMap {
		namesSet[n] = struct{}{}
	}
	for n := range agentsMap {
		namesSet[n] = struct{}{}
	}
	names := make([]string, 0, len(namesSet))
	for n := range namesSet {
		names = append(names, n)
	}
	sort.Strings(names)

	skills := make([]LocalSkillItem, 0, len(names))
	visibleCount := 0
	isolatedCount := 0
	for _, name := range names {
		gInfo, inGemini := geminiMap[name]
		aInfo, inAgents := agentsMap[name]

		primaryPath := gInfo.path
		targetPath := gInfo.targetPath
		if !inGemini {
			primaryPath = aInfo.path
			targetPath = aInfo.targetPath
		}
		isolated := inAgents && !inGemini && isAntiRecursionSkillName(name)
		if inGemini {
			visibleCount++
		}
		if isolated {
			isolatedCount++
		}
		skills = append(skills, LocalSkillItem{
			Name:                  name,
			VisibleInGeminiApp:    inGemini,
			InAgentsDir:           inAgents,
			IsolatedAntiRecursion: isolated,
			Path:                  primaryPath,
			TargetPath:            targetPath,
		})
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"total":         len(skills),
		"visibleCount":  visibleCount,
		"isolatedCount": isolatedCount,
		"skills":        skills,
	})
}
