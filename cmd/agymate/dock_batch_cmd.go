package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/realchendahuang/AgyMate/internal/config"
	"github.com/realchendahuang/AgyMate/internal/dock"
)

func runDockFleetStatus(asJSON bool) error {
	cfg := loadCfg()
	mgr := newDockManagerFromConfig(cfg)
	snap := dock.NativeSnapshotToFleet(mgr.Snapshot(context.Background(), false), time.Now())
	if asJSON {
		printJSON(snap)
		return nil
	}
	fmt.Printf("AgyMate Dock · Fleet 状态（%s）\n", firstStr(snap.StateDir, "-"))
	fmt.Printf("活跃 %d · 24h 运行 %d · 成功率 %.1f%% · 平均耗时 %.1fs\n",
		snap.ActiveCount, snap.TotalRuns24h, snap.SuccessRate, snap.AvgLatencySec)
	if len(snap.ActiveTasks) == 0 {
		fmt.Println("当前没有活跃任务。")
	} else {
		fmt.Println("\n活跃任务：")
		for _, t := range snap.ActiveTasks {
			fmt.Printf("  [%s] %s %s\n", t.TaskID, t.Status, t.Dir)
		}
	}
	if len(snap.RecentTasks) > 0 {
		fmt.Println("\n最近任务：")
		for i, t := range snap.RecentTasks {
			if i >= 8 {
				break
			}
			fmt.Printf("  [%s] %s %s\n", t.TaskID, t.Status, t.Dir)
		}
	}
	if len(snap.ActiveBatches) > 0 {
		fmt.Println("\n活跃 batch：")
		for _, b := range snap.ActiveBatches {
			fmt.Printf("  %s · %d/%d 完成 · %d 失败\n", b.BatchID, b.Done, b.Total, b.Failed)
		}
	}
	return nil
}

func newDockManagerFromConfig(cfg config.Config) *dock.Manager {
	return dock.NewManager(dockEngineConfigFromConfig(cfg))
}

func readBatchSpec(path string) ([]byte, string, error) {
	if strings.TrimSpace(path) == "-" {
		raw, err := io.ReadAll(os.Stdin)
		base, _ := os.Getwd()
		return raw, base, err
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, "", err
	}
	raw, err := os.ReadFile(abs)
	return raw, filepath.Dir(abs), err
}

func resolveBatchBriefPaths(spec *dock.BatchSpec, baseDir string) {
	for i := range spec.Tasks {
		brief := strings.TrimSpace(spec.Tasks[i].Brief)
		if brief != "" && !filepath.IsAbs(brief) {
			spec.Tasks[i].Brief = filepath.Join(baseDir, brief)
		}
	}
}

func printBatchStatus(status dock.BatchStatus) {
	fmt.Printf("batch %s · %s · 总计 %d / 完成 %d / 进行 %d / 失败 %d\n",
		status.BatchID, status.Status, status.Total, status.Done, status.Active, status.Failed)
	for _, t := range status.Tasks {
		errPart := ""
		if t.Error != "" {
			errPart = " 原因=" + t.Error
		}
		fmt.Printf("  - [%s] %s %s%s\n", firstStr(t.TaskID, "(pending)"), t.Status, t.Dir, errPart)
	}
}

func startBatchViaHub(cfg config.Config, spec dock.BatchSpec) (dock.BatchManifest, dock.BatchStatus, error) {
	body, err := json.Marshal(spec)
	if err != nil {
		return dock.BatchManifest{}, dock.BatchStatus{}, err
	}
	resp, err := hubRequest(http.MethodPost, "http://"+cfg.ListenAddr+"/api/dock/batch", body, 15*time.Second)
	if err != nil {
		return dock.BatchManifest{}, dock.BatchStatus{}, fmt.Errorf("Hub 未运行或不可达：%w（可加 --local 在本进程运行）", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	if resp.StatusCode != http.StatusAccepted && resp.StatusCode != http.StatusOK {
		if be := parseDispatchBlockedJSON(raw); be != nil {
			return dock.BatchManifest{}, dock.BatchStatus{}, be
		}
		return dock.BatchManifest{}, dock.BatchStatus{}, fmt.Errorf("Hub 返回 %d：%s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var out struct {
		OK     bool               `json:"ok"`
		Batch  dock.BatchManifest `json:"batch"`
		Status dock.BatchStatus   `json:"status"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return dock.BatchManifest{}, dock.BatchStatus{}, err
	}
	if !out.OK {
		return dock.BatchManifest{}, dock.BatchStatus{}, fmt.Errorf("Hub 拒绝 batch：%s", strings.TrimSpace(string(raw)))
	}
	return out.Batch, out.Status, nil
}

func fetchBatchViaHub(cfg config.Config, batchID string, wait bool, timeout time.Duration) (dock.BatchStatus, error) {
	batchID = strings.TrimSpace(batchID)
	if err := dock.ValidateBatchID(batchID); err != nil {
		return dock.BatchStatus{}, err
	}
	endpoint := "http://" + cfg.ListenAddr + "/api/dock/batches/" + url.PathEscape(batchID)
	if wait {
		secs := int(timeout.Seconds())
		if secs <= 0 {
			secs = 1800
		}
		endpoint += fmt.Sprintf("?wait=1&timeout=%d", secs)
	}
	resp, err := hubRequest(http.MethodGet, endpoint, nil, timeout+15*time.Second)
	if err != nil {
		return dock.BatchStatus{}, fmt.Errorf("Hub 不可达：%w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	if resp.StatusCode != http.StatusOK {
		return dock.BatchStatus{}, fmt.Errorf("Hub 返回 %d：%s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var out struct {
		OK     bool             `json:"ok"`
		Status dock.BatchStatus `json:"status"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return dock.BatchStatus{}, err
	}
	if !out.OK {
		return dock.BatchStatus{}, fmt.Errorf("Hub 返回失败：%s", strings.TrimSpace(string(raw)))
	}
	return out.Status, nil
}

func printBatchOverflowNotice(w io.Writer, manifest dock.BatchManifest) {
	if len(manifest.OverflowTasks) == 0 {
		return
	}
	notice := strings.TrimSpace(manifest.OverflowNotice)
	if notice == "" {
		notice = fmt.Sprintf("[FALLBACK_TO_NATIVE_SWARM] Gemini.app 槽位不足，%d 个溢出任务请立即使用原生 /swarm 或 invoke_subagent 并行接管。", len(manifest.OverflowTasks))
	}
	fmt.Fprintln(w, notice)
	fmt.Fprintf(w, "overflow_tasks (%d): %s\n", len(manifest.OverflowTasks), strings.Join(manifest.OverflowTasks, ", "))
}

func cmdDockBatch() *cobra.Command {
	var (
		specPath      string
		maxConcurrent int
		onFull        string
		watch         bool
		local         bool
		asJSON        bool
		timeout       time.Duration
	)
	cmd := &cobra.Command{
		Use:   "batch",
		Short: "按 JSON 规格并发派发一批任务（原生 Go 引擎，默认交给 Hub 托管）",
		RunE: func(cmd *cobra.Command, _ []string) error {
			raw, baseDir, err := readBatchSpec(specPath)
			if err != nil {
				return fmt.Errorf("读取 batch 规格失败：%w", err)
			}
			spec, err := dock.ParseBatchSpec(raw)
			if err != nil {
				return err
			}
			if maxConcurrent > 0 {
				spec.MaxConcurrent = maxConcurrent
			}
			if strings.TrimSpace(onFull) != "" {
				spec.OnFull = strings.TrimSpace(onFull)
			}
			resolveBatchBriefPaths(&spec, baseDir)

			out := cmd.OutOrStdout()
			errOut := cmd.ErrOrStderr()

			if local {
				mgr := newDockManagerFromConfig(loadCfg())
				manifest, err := mgr.StartBatch(context.Background(), spec)
				if err != nil {
					var be *dock.DispatchBlockedError
					if errors.As(err, &be) {
						return renderDispatchBlockedError(be, asJSON, out, errOut)
					}
					return err
				}
				printBatchOverflowNotice(errOut, manifest)
				if !asJSON {
					fmt.Fprintf(out, "batch %s 已启动（%d 任务）\n", manifest.BatchID, len(manifest.Tasks))
				}
				if watch {
					status, werr := mgr.WatchBatch(context.Background(), manifest.BatchID, timeout)
					if werr != nil {
						return werr
					}
					if asJSON {
						writeJSON(out, status)
					} else {
						printBatchStatus(status)
					}
				} else if asJSON {
					writeJSON(out, manifest)
				}
				return nil
			}

			cfg := loadCfg()
			manifest, status, err := startBatchViaHub(cfg, spec)
			if err != nil {
				var be *dock.DispatchBlockedError
				if errors.As(err, &be) {
					return renderDispatchBlockedError(be, asJSON, out, errOut)
				}
				return err
			}
			printBatchOverflowNotice(errOut, manifest)
			if asJSON {
				writeJSON(out, map[string]any{"batch": manifest, "status": status})
			} else {
				fmt.Fprintf(out, "batch %s 已交给 Hub（%d 任务，并发上限 %d）\n", manifest.BatchID, len(manifest.Tasks), manifest.MaxConcurrent)
			}
			if watch {
				finalStatus, werr := fetchBatchViaHub(cfg, manifest.BatchID, true, timeout)
				if werr != nil {
					return werr
				}
				if asJSON {
					writeJSON(out, finalStatus)
				} else {
					printBatchStatus(finalStatus)
				}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&specPath, "spec", "", "batch JSON 规格文件路径或 '-'（标准输入）")
	cmd.Flags().IntVar(&maxConcurrent, "max-concurrent", 0, "最大并发任务数（默认 4，上限 15）")
	cmd.Flags().StringVar(&onFull, "on-full", "", "槽位满载策略覆盖（fallback=溢出任务回退原生 / queue=排队等待）")
	cmd.Flags().BoolVar(&watch, "watch", false, "启动后阻塞等待整批任务结束")
	cmd.Flags().BoolVar(&local, "local", false, "在本进程运行（不经过 Hub；进程退出会中断调度）")
	cmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 输出")
	cmd.Flags().DurationVar(&timeout, "timeout", 30*time.Minute, "watch 超时时间")
	return cmd
}

func cmdDockWatch() *cobra.Command {
	var (
		batchID  string
		tasksArg string
		asJSON   bool
		timeout  time.Duration
	)
	cmd := &cobra.Command{
		Use:   "watch",
		Short: "等待一个 batch 或一组任务达到终态",
		RunE: func(_ *cobra.Command, _ []string) error {
			mgr := newDockManagerFromConfig(loadCfg())
			if strings.TrimSpace(batchID) != "" {
				status, err := mgr.WatchBatch(context.Background(), strings.TrimSpace(batchID), timeout)
				if err != nil {
					return err
				}
				if asJSON {
					printJSON(status)
				} else {
					printBatchStatus(status)
				}
				return nil
			}
			ids := splitTaskIDs(tasksArg)
			if len(ids) == 0 {
				return fmt.Errorf("watch 需要 --batch 或 --tasks")
			}
			status, err := watchTasks(mgr, ids, timeout)
			if err != nil {
				return err
			}
			if asJSON {
				printJSON(status)
			} else {
				for _, t := range status.Tasks {
					fmt.Printf("[%s] %s %s\n", t.TaskID, t.Status, t.Dir)
				}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&batchID, "batch", "", "batch ID")
	cmd.Flags().StringVar(&tasksArg, "tasks", "", "任务 ID 列表（逗号或空格分隔）")
	cmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 输出")
	cmd.Flags().DurationVar(&timeout, "timeout", 30*time.Minute, "等待超时时间")
	return cmd
}

func splitTaskIDs(raw string) []string {
	fields := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t' || r == '\n'
	})
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		if v := strings.TrimSpace(f); v != "" {
			out = append(out, v)
		}
	}
	return out
}

func watchTasks(mgr *dock.Manager, ids []string, timeout time.Duration) (dock.BatchStatus, error) {
	deadline := time.Now().Add(timeout)
	status := dock.BatchStatus{Tasks: make([]dock.BatchTaskStatus, 0, len(ids)), Total: len(ids)}
	for {
		status.Tasks = status.Tasks[:0]
		status.Done, status.Failed, status.Active = 0, 0, 0
		for _, id := range ids {
			item := dock.BatchTaskStatus{TaskID: id, Status: "pending"}
			if st, ok := mgr.FindTask(id); ok {
				item.Status = st.Status
				item.AppState = st.AppState
				item.Dir = st.Dir
				item.ConvID = st.ConvID
				item.Error = st.Error
				item.PID = st.PID
			}
			switch item.Status {
			case "done":
				status.Done++
			case "failed", "timeout", "cancelled", "canceled", "exited":
				status.Failed++
			default:
				status.Active++
			}
			status.Tasks = append(status.Tasks, item)
		}
		if status.Active == 0 {
			if status.Failed == 0 {
				status.Status = "done"
			} else if status.Done > 0 {
				status.Status = "partial"
			} else {
				status.Status = "failed"
			}
			return status, nil
		}
		if time.Now().After(deadline) {
			return status, fmt.Errorf("等待任务终态超时（%s）", timeout)
		}
		time.Sleep(time.Second)
	}
}

func cmdDockCancel() *cobra.Command {
	var (
		batchID string
		taskID  string
		asJSON  bool
	)
	cmd := &cobra.Command{
		Use:   "cancel",
		Short: "取消一个原生 batch 或任务（通过 Hub）",
		RunE: func(_ *cobra.Command, _ []string) error {
			cfg := loadCfg()
			switch {
			case strings.TrimSpace(batchID) != "":
				bid := strings.TrimSpace(batchID)
				if err := dock.ValidateBatchID(bid); err != nil {
					return err
				}
				resp, err := hubRequest(http.MethodPost, "http://"+cfg.ListenAddr+"/api/dock/batches/"+url.PathEscape(bid)+"/cancel", []byte("{}"), 15*time.Second)
				if err != nil {
					return fmt.Errorf("Hub 不可达：%w", err)
				}
				defer resp.Body.Close()
				raw, _ := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
				if resp.StatusCode != http.StatusOK {
					return fmt.Errorf("Hub 返回 %d：%s", resp.StatusCode, strings.TrimSpace(string(raw)))
				}
				if asJSON {
					fmt.Println(string(raw))
				} else {
					fmt.Printf("batch %s 取消请求已发送\n", bid)
				}
				return nil
			case strings.TrimSpace(taskID) != "":
				tid := strings.TrimSpace(taskID)
				if err := dock.ValidateTaskID(tid); err != nil {
					return err
				}
				resp, err := hubRequest(http.MethodPost, "http://"+cfg.ListenAddr+"/api/dock/tasks/"+url.PathEscape(tid)+"/cancel", []byte("{}"), 15*time.Second)
				if err != nil {
					return fmt.Errorf("Hub 不可达：%w", err)
				}
				defer resp.Body.Close()
				raw, _ := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
				if resp.StatusCode != http.StatusOK {
					return fmt.Errorf("Hub 返回 %d：%s", resp.StatusCode, strings.TrimSpace(string(raw)))
				}
				if asJSON {
					fmt.Println(string(raw))
				} else {
					fmt.Printf("任务 %s 取消请求已发送\n", taskID)
				}
				return nil
			default:
				return fmt.Errorf("cancel 需要 --batch 或 --task")
			}
		},
	}
	cmd.Flags().StringVar(&batchID, "batch", "", "batch ID")
	cmd.Flags().StringVar(&taskID, "task", "", "任务 ID")
	cmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 输出")
	return cmd
}

func cmdDockBatches() *cobra.Command {
	var (
		limit  int
		asJSON bool
	)
	cmd := &cobra.Command{
		Use:   "batches",
		Short: "列出最近的原生 batch",
		RunE: func(_ *cobra.Command, _ []string) error {
			cfg := loadCfg()
			url := fmt.Sprintf("http://%s/api/dock/batches?limit=%d", cfg.ListenAddr, limit)
			resp, err := hubRequest(http.MethodGet, url, nil, 10*time.Second)
			if err != nil {
				return fmt.Errorf("Hub 不可达：%w", err)
			}
			defer resp.Body.Close()
			raw, _ := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
			if resp.StatusCode != http.StatusOK {
				return fmt.Errorf("Hub 返回 %d：%s", resp.StatusCode, strings.TrimSpace(string(raw)))
			}
			if asJSON {
				fmt.Println(string(raw))
				return nil
			}
			var out struct {
				Batches []dock.BatchStatus `json:"batches"`
			}
			if err := json.Unmarshal(raw, &out); err != nil {
				return err
			}
			for _, b := range out.Batches {
				fmt.Printf("- %s · %s · %d/%d 完成 · %d 失败\n", b.BatchID, b.Status, b.Done, b.Total, b.Failed)
			}
			return nil
		},
	}
	cmd.Flags().IntVar(&limit, "limit", 20, "返回条数上限")
	cmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 输出")
	return cmd
}
