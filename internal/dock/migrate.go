package dock

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// LegacyMigrationReport summarizes a one-way import from a GeminiDock Python
// state directory into the native AgyMate Dock state directory.
type LegacyMigrationReport struct {
	Source      string   `json:"source"`
	Dest        string   `json:"dest"`
	ActiveTasks int      `json:"activeTasks"`
	Copied      []string `json:"copied"`
	Skipped     []string `json:"skipped"`
}

// MigrateLegacyState copies durable GeminiDock state (pool, ledger, terminal
// task history, batch manifests) into the native state directory. Active Python
// tasks are never imported unless force is true, because their PIDs and writers
// still belong to the Python engine.
func (m *Manager) MigrateLegacyState(sourceDir string, dryRun, force bool) (LegacyMigrationReport, error) {
	source := ResolveFleetStateDir(sourceDir)
	dest := m.Engine().StateDir()
	report := LegacyMigrationReport{Source: source, Dest: dest, Copied: []string{}, Skipped: []string{}}
	if samePath(source, dest) {
		return report, fmt.Errorf("源目录与原生状态目录相同：%s", source)
	}
	collector := NewFleetCollector(source)
	legacy := collector.Collect(true, 5)
	report.ActiveTasks = legacy.ActiveCount
	if report.ActiveTasks > 0 && !force && !dryRun {
		return report, fmt.Errorf("仍有 %d 个 Python 任务在运行；等它们结束后再迁移，或加 --force 强制复制历史状态", report.ActiveTasks)
	}
	if err := os.MkdirAll(dest, 0o700); err != nil && !dryRun {
		return report, err
	}

	copyFile := func(rel string, skipIfExists bool) {
		src := filepath.Join(source, rel)
		dst := filepath.Join(dest, rel)
		info, err := os.Stat(src)
		if err != nil || info.IsDir() {
			report.Skipped = append(report.Skipped, rel)
			return
		}
		if skipIfExists {
			if _, err := os.Stat(dst); err == nil {
				report.Skipped = append(report.Skipped, rel+" (exists)")
				return
			}
		}
		if dryRun {
			report.Copied = append(report.Copied, rel)
			return
		}
		raw, err := os.ReadFile(src)
		if err != nil {
			report.Skipped = append(report.Skipped, rel+" (read error)")
			return
		}
		if err := AtomicWriteFile(dst, raw, info.Mode().Perm()); err != nil {
			report.Skipped = append(report.Skipped, rel+" (write error)")
			return
		}
		report.Copied = append(report.Copied, rel)
	}

	for _, rel := range []string{"conv_pool.json", "conv_ledger.jsonl", "guardian.json"} {
		copyFile(rel, true)
	}

	// Terminal task history (skip active Python tasks unless force).
	tasksDir := filepath.Join(source, "tasks")
	if entries, err := os.ReadDir(tasksDir); err == nil {
		for _, ent := range entries {
			if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".json") {
				continue
			}
			rel := filepath.Join("tasks", ent.Name())
			if !force {
				raw, rerr := os.ReadFile(filepath.Join(tasksDir, ent.Name()))
				if rerr != nil {
					report.Skipped = append(report.Skipped, rel+" (read error)")
					continue
				}
				var st TaskState
				if json.Unmarshal(raw, &st) == nil && !isTerminalTaskStatus(st.Status) {
					report.Skipped = append(report.Skipped, rel+" (active)")
					continue
				}
			}
			copyFile(rel, true)
		}
	}

	// Batch manifests are immutable once written.
	batchesDir := filepath.Join(source, "batches")
	if entries, err := os.ReadDir(batchesDir); err == nil {
		for _, ent := range entries {
			if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".json") {
				continue
			}
			copyFile(filepath.Join("batches", ent.Name()), true)
		}
	}

	return report, nil
}

func samePath(a, b string) bool {
	ca, ea := filepath.Abs(a)
	cb, eb := filepath.Abs(b)
	if ea != nil || eb != nil {
		return a == b
	}
	return filepath.Clean(ca) == filepath.Clean(cb)
}
