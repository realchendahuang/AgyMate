package colab

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

const (
	remoteWorkbenchDir   = "/root/.colab-playground"
	remoteWatchdogScript = "/root/.colab-playground/watchdog.py"
	remoteWatchdogConfig = "/root/.colab-playground/watchdog.json"
	remoteHeartbeatPath  = "/root/.colab-playground/heartbeat"
	remoteWatchdogLog    = "/root/.colab-playground/watchdog.log"
)

// GPUProbeResult reports the actual GPU hardware assigned to a Colab VM.
type GPUProbeResult struct {
	GPUName   string  `json:"gpuName"`
	VRAMMiB   int     `json:"vramMib"`
	VRAMGiB   float64 `json:"vramGib"`
	UsedMiB   int     `json:"usedMib"`
	UtilPct   float64 `json:"utilPct"`
	CheckedAt int64   `json:"checkedAt"`
}

// WatchdogStartConfig specifies deadline and idle protection for the VM-side watchdog.py process.
type WatchdogStartConfig struct {
	MaxDuration time.Duration
	IdleTimeout time.Duration
	Grace       time.Duration
}

// ProbeGPU queries nvidia-smi inside the Colab VM over `colab exec` (never touching the SSH slot).
func (d *CLIDriver) ProbeGPU(ctx context.Context, stateFile, session string) (GPUProbeResult, error) {
	py := `
import json, subprocess
try:
    out = subprocess.check_output(
        ["nvidia-smi", "--query-gpu=name,memory.total,memory.used,utilization.gpu", "--format=csv,noheader,nounits"],
        text=True, timeout=15
    ).strip().splitlines()
    if out:
        parts = [p.strip() for p in out[0].split(",")]
        print("AGYMATE_GPU:" + json.dumps({
            "gpuName": parts[0] if len(parts) > 0 else "",
            "vramMib": int(float(parts[1])) if len(parts) > 1 else 0,
            "usedMib": int(float(parts[2])) if len(parts) > 2 else 0,
            "utilPct": float(parts[3]) if len(parts) > 3 else 0.0,
        }))
    else:
        print("AGYMATE_GPU:" + json.dumps({"gpuName": "CPU", "vramMib": 0, "usedMib": 0, "utilPct": 0.0}))
except Exception:
    print("AGYMATE_GPU:" + json.dumps({"gpuName": "CPU", "vramMib": 0, "usedMib": 0, "utilPct": 0.0}))
`
	out, err := d.ExecPython(ctx, stateFile, session, py, 30*time.Second)
	if err != nil {
		return GPUProbeResult{}, err
	}
	payload, ok := extractMarkerJSON(out, "AGYMATE_GPU:")
	if !ok {
		return GPUProbeResult{}, fmt.Errorf("未从 VM 输出中解析到 GPU 信息：%s", strings.TrimSpace(out))
	}
	var res GPUProbeResult
	if err := json.Unmarshal([]byte(payload), &res); err != nil {
		return GPUProbeResult{}, err
	}
	res.VRAMGiB = float64(res.VRAMMiB) / 1024.0
	res.CheckedAt = time.Now().Unix()
	return res, nil
}

// StartWatchdog uploads and starts detached watchdog.py on the Colab VM so the VM releases itself
// via POST http://$TBE_RUNTIME_ADDR/unassign at deadline or after sustained idle, even if the local laptop sleeps.
func (d *CLIDriver) StartWatchdog(ctx context.Context, stateFile, session string, wcfg WatchdogStartConfig) (deadlineEpoch int64, err error) {
	maxSec := int64(wcfg.MaxDuration.Seconds())
	if maxSec <= 0 {
		maxSec = 4 * 3600
	}
	idleSec := int64(wcfg.IdleTimeout.Seconds())
	if idleSec < 0 {
		idleSec = 0
	}
	graceSec := int64(wcfg.Grace.Seconds())
	if graceSec <= 0 {
		graceSec = 300
	}

	scriptB64 := base64.StdEncoding.EncodeToString([]byte(watchdogScript))
	py := fmt.Sprintf(`
import base64, json, os, subprocess, sys, time
os.makedirs(%q, exist_ok=True)
with open(%q, "wb") as fh:
    fh.write(base64.b64decode(%q))
os.chmod(%q, 0o755)
now = time.time()
deadline = now + %d
cfg = {
    "deadline_epoch": deadline,
    "idle_timeout_s": %s,
    "cancelled": False,
    "runtime_addr": os.environ.get("TBE_RUNTIME_ADDR", ""),
    "heartbeat": %q,
    "log": %q,
    "poll_s": 15,
    "grace_s": %d,
    "started": now,
}
tmp = %q + ".tmp"
with open(tmp, "w") as fh:
    json.dump(cfg, fh)
os.replace(tmp, %q)
with open(%q, "a"):
    pass
os.utime(%q, None)
p = subprocess.Popen(
    [sys.executable, %q, %q],
    stdin=subprocess.DEVNULL,
    stdout=subprocess.DEVNULL,
    stderr=subprocess.DEVNULL,
    start_new_session=True,
    close_fds=True,
)
print("AGYMATE_WD:" + json.dumps({"pid": p.pid, "deadlineEpoch": int(deadline)}))
`,
		remoteWorkbenchDir,
		remoteWatchdogScript, scriptB64,
		remoteWatchdogScript,
		maxSec,
		nullableIntPy(idleSec),
		remoteHeartbeatPath,
		remoteWatchdogLog,
		graceSec,
		remoteWatchdogConfig, remoteWatchdogConfig,
		remoteHeartbeatPath, remoteHeartbeatPath,
		remoteWatchdogScript, remoteWatchdogConfig,
	)

	out, err := d.ExecPython(ctx, stateFile, session, py, 30*time.Second)
	if err != nil {
		return 0, fmt.Errorf("启动 VM 看门狗失败：%w", err)
	}
	payload, ok := extractMarkerJSON(out, "AGYMATE_WD:")
	if !ok {
		return 0, fmt.Errorf("未从 VM 输出中解析到看门狗状态（输出：%s）", strings.TrimSpace(out))
	}
	var parsed struct {
		DeadlineEpoch int64 `json:"deadlineEpoch"`
	}
	if err := json.Unmarshal([]byte(payload), &parsed); err != nil || parsed.DeadlineEpoch <= 0 {
		return 0, fmt.Errorf("看门狗返回了无效截止时间：%s", payload)
	}
	return parsed.DeadlineEpoch, nil
}

// ExtendWatchdog adds delta duration to the VM watchdog's deadline_epoch atomically via `colab exec`.
func (d *CLIDriver) ExtendWatchdog(ctx context.Context, stateFile, session string, delta time.Duration) (int64, error) {
	addSec := int64(delta.Seconds())
	if addSec <= 0 {
		addSec = 2 * 3600
	}
	py := fmt.Sprintf(`
import json, os, time
path = %q
cfg = {}
if os.path.exists(path):
    with open(path) as fh:
        cfg = json.load(fh)
base = max(time.time(), float(cfg.get("deadline_epoch") or time.time()))
cfg["deadline_epoch"] = base + %d
cfg["cancelled"] = False
tmp = path + ".tmp"
with open(tmp, "w") as fh:
    json.dump(cfg, fh)
os.replace(tmp, path)
print("AGYMATE_WD_EXT:" + json.dumps({"deadlineEpoch": int(cfg["deadline_epoch"])}))
`, remoteWatchdogConfig, addSec)
	out, err := d.ExecPython(ctx, stateFile, session, py, 25*time.Second)
	if err != nil {
		return 0, fmt.Errorf("延长看门狗时长失败：%w", err)
	}
	payload, ok := extractMarkerJSON(out, "AGYMATE_WD_EXT:")
	if !ok {
		return 0, fmt.Errorf("未从 VM 输出中解析到续期结果（输出：%s）", strings.TrimSpace(out))
	}
	var parsed struct {
		DeadlineEpoch int64 `json:"deadlineEpoch"`
	}
	if err := json.Unmarshal([]byte(payload), &parsed); err != nil || parsed.DeadlineEpoch <= 0 {
		return 0, fmt.Errorf("看门狗续期返回了无效截止时间：%s", payload)
	}
	return parsed.DeadlineEpoch, nil
}

func nullableIntPy(v int64) string {
	if v <= 0 {
		return "None"
	}
	return fmt.Sprintf("%d", v)
}

func extractMarkerJSON(output, marker string) (string, bool) {
	lines := strings.Split(output, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		ln := strings.TrimSpace(lines[i])
		if idx := strings.Index(ln, marker); idx >= 0 {
			return strings.TrimSpace(ln[idx+len(marker):]), true
		}
	}
	return "", false
}
