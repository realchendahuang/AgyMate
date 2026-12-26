package dock

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func legacyPythonTasksActive() bool {
	return NewFleetCollector("").Collect(true, 1).ActiveCount > 0
}

// ChatOptions configures a lightweight Gemini.app chat turn (no project task dir).
type ChatOptions struct {
	Dir         string
	BriefText   string
	BriefPath   string
	OutPath     string
	ConvID      string
	Model       string
	Tool        string
	Notebook    string
	Gem         string
	Attachments []string
	TimeoutMin  float64
	NewConv     bool
}

// ChatResult is the outcome of RunChat.
type ChatResult struct {
	ExitCode  int    `json:"exitCode"`
	ConvID    string `json:"convId,omitempty"`
	ReplyText string `json:"replyText,omitempty"`
	OutPath   string `json:"outPath,omitempty"`
	Error     string `json:"error,omitempty"`
}

// RunChat dispatches a lightweight chat prompt, waits for completion, and reads
// the assistant reply via the full AX helper.
func (e *Engine) RunChat(ctx context.Context, opts ChatOptions) ChatResult {
	prompt := strings.TrimSpace(opts.BriefText)
	if prompt == "" && strings.TrimSpace(opts.BriefPath) != "" {
		raw, err := os.ReadFile(configExpandPath(opts.BriefPath))
		if err != nil {
			return ChatResult{ExitCode: ExitBadArgs, Error: fmt.Sprintf("读取 brief 失败：%v", err)}
		}
		prompt = strings.TrimSpace(string(raw))
	}
	if prompt == "" {
		return ChatResult{ExitCode: ExitBadArgs, Error: "chat 需要 --brief / --brief-text / --prompt"}
	}
	timeoutMin := opts.TimeoutMin
	if timeoutMin <= 0 {
		timeoutMin = DefaultTimeoutMin
	}
	if !opts.NewConv && legacyPythonTasksActive() {
		opts.NewConv = true
	}
	deadline := time.Now().Add(time.Duration(timeoutMin * float64(time.Minute)))
	dir := ""
	if strings.TrimSpace(opts.Dir) != "" {
		dir = CanonicalPath(opts.Dir)
	}

	lease, ok, err := AcquireFairLock(ctx, e.stateDir, "dispatch-chat", LockPriorityLow, e.dispatchTimeout())
	if err != nil || !ok {
		return ChatResult{ExitCode: ExitMountOrPoolFailed, Error: "等待派发锁超时"}
	}
	targetConv := strings.TrimSpace(opts.ConvID)
	var args []string
	if targetConv != "" {
		args = []string{"continue-conv", "--conv-id", targetConv, "--mode", "chat", "--prompt", prompt}
		if dir != "" {
			args = append(args, "--mount-dir", dir)
		}
	} else {
		args = []string{"dispatch", "--mode", "chat", "--prompt", prompt, "--skip-post-wait"}
		if dir != "" {
			args = append(args, "--dir", dir)
		}
	}
	args = appendRunHelperOptions(args, RunOptions{
		Model: opts.Model, Tool: opts.Tool, Notebook: opts.Notebook, Gem: opts.Gem,
		Attachments: opts.Attachments, NewConv: opts.NewConv && targetConv == "",
	})
	code, resp := e.RunHelperJSON(ctx, args, e.helperCallTimeout())
	lease.Release()
	if code != 0 || !resp.OK {
		return ChatResult{ExitCode: firstNonZero(code, ExitSendFailed), ConvID: resp.ConvID, Error: firstNonEmptyStr(resp.Error, resp.Message, "chat 派发失败")}
	}
	convID := firstNonEmptyStr(strings.TrimSpace(resp.ConvID), targetConv)
	if convID == "" {
		return ChatResult{ExitCode: ExitSendFailed, Error: "chat 派发未返回 conv_id"}
	}

	for time.Now().Before(deadline) {
		stCode, st := e.RunHelperJSON(ctx, []string{"conv-status", "--conv-id", convID}, e.helperConvStatusTimeout())
		if stCode == 0 && st.OK && st.ConvFound {
			if st.NeedsAttention {
				return ChatResult{ExitCode: ExitNeedsAttention, ConvID: convID, Error: "会话需要人工确认"}
			}
			if !st.InProgress {
				break
			}
		}
		select {
		case <-ctx.Done():
			return ChatResult{ExitCode: ExitInterrupted, ConvID: convID, Error: ctx.Err().Error()}
		case <-time.After(DefaultPollSec * time.Second):
		}
	}
	if time.Now().After(deadline) {
		return ChatResult{ExitCode: ExitTimeout, ConvID: convID, Error: fmt.Sprintf("chat 等待超时（%.0f 分钟）", timeoutMin)}
	}

	rc, rr := e.RunHelperJSON(ctx, []string{"read-conv-reply", "--conv-id", convID}, e.helperCallTimeout())
	if rc != 0 || !rr.OK {
		return ChatResult{ExitCode: firstNonZero(rc, ExitHelperError), ConvID: convID, Error: firstNonEmptyStr(rr.Error, "读取会话回复失败")}
	}
	reply := strings.TrimSpace(rr.ReplyText)
	res := ChatResult{ExitCode: ExitOK, ConvID: convID, ReplyText: reply}
	if strings.TrimSpace(opts.OutPath) != "" {
		out := configExpandPath(opts.OutPath)
		if err := os.MkdirAll(filepath.Dir(out), 0o700); err != nil {
			res.ExitCode = ExitBadArgs
			res.Error = err.Error()
			return res
		}
		if err := AtomicWriteFile(out, []byte(reply+"\n"), 0o600); err != nil {
			res.ExitCode = ExitBadArgs
			res.Error = err.Error()
			return res
		}
		res.OutPath = out
	}
	return res
}

// MediaOptions configures one native media-generation task.
type MediaOptions struct {
	Kind        string // image | video | music
	Prompt      string
	OutDir      string
	Dir         string
	Aspect      string
	Model       string
	Tool        string
	Notebook    string
	Gem         string
	Attachments []string
	TimeoutMin  float64
	NewConv     bool
}

// MediaResult is the outcome of RunMedia.
type MediaResult struct {
	ExitCode int      `json:"exitCode"`
	ConvID   string   `json:"convId,omitempty"`
	OutDir   string   `json:"outDir,omitempty"`
	Files    []string `json:"files"`
	Error    string   `json:"error,omitempty"`
}

// RunMedia dispatches a Gemini.app media mode, waits for completion, and
// downloads generated files into OutDir.
func (e *Engine) RunMedia(ctx context.Context, opts MediaOptions) MediaResult {
	kind := strings.ToLower(strings.TrimSpace(opts.Kind))
	switch kind {
	case "image", "video", "music":
	default:
		return MediaResult{ExitCode: ExitBadArgs, Error: "media --kind 必须是 image / video / music"}
	}
	prompt := strings.TrimSpace(opts.Prompt)
	if prompt == "" {
		return MediaResult{ExitCode: ExitBadArgs, Error: "media 需要 --prompt"}
	}
	if v := strings.TrimSpace(opts.Aspect); v != "" {
		prompt += "\n（画幅比例：" + v + "）"
	}
	outDir := strings.TrimSpace(opts.OutDir)
	if outDir == "" {
		outDir = filepath.Join(mustGetwd(), "media-output")
	}
	outDir = configExpandPath(outDir)
	if err := os.MkdirAll(outDir, 0o700); err != nil {
		return MediaResult{ExitCode: ExitBadArgs, Error: fmt.Sprintf("创建输出目录失败：%v", err)}
	}
	timeoutMin := opts.TimeoutMin
	if timeoutMin <= 0 {
		timeoutMin = DefaultTimeoutMin
	}
	if !opts.NewConv && legacyPythonTasksActive() {
		opts.NewConv = true
	}
	deadline := time.Now().Add(time.Duration(timeoutMin * float64(time.Minute)))

	dir := ""
	if strings.TrimSpace(opts.Dir) != "" {
		dir = CanonicalPath(opts.Dir)
	}
	lease, ok, err := AcquireFairLock(ctx, e.stateDir, "dispatch-media", LockPriorityLow, e.dispatchTimeout())
	if err != nil || !ok {
		return MediaResult{ExitCode: ExitMountOrPoolFailed, Error: "等待派发锁超时"}
	}
	args := []string{"dispatch", "--mode", kind, "--prompt", prompt, "--skip-post-wait"}
	if dir != "" {
		args = append(args, "--dir", dir)
	}
	args = appendRunHelperOptions(args, RunOptions{
		Model: opts.Model, Tool: opts.Tool, Notebook: opts.Notebook, Gem: opts.Gem,
		Attachments: opts.Attachments, NewConv: opts.NewConv,
	})
	code, resp := e.RunHelperJSON(ctx, args, e.helperCallTimeout())
	lease.Release()
	if code != 0 || !resp.OK {
		return MediaResult{ExitCode: firstNonZero(code, ExitSendFailed), ConvID: resp.ConvID, Error: firstNonEmptyStr(resp.Error, resp.Message, "media 派发失败")}
	}
	convID := strings.TrimSpace(resp.ConvID)
	if convID == "" {
		return MediaResult{ExitCode: ExitSendFailed, Error: "media 派发未返回 conv_id"}
	}

	for time.Now().Before(deadline) {
		stCode, st := e.RunHelperJSON(ctx, []string{"conv-status", "--conv-id", convID}, e.helperConvStatusTimeout())
		if stCode == 0 && st.OK && st.ConvFound {
			if st.NeedsAttention {
				return MediaResult{ExitCode: ExitNeedsAttention, ConvID: convID, Error: "媒体生成需要人工确认"}
			}
			if !st.InProgress {
				break
			}
		}
		select {
		case <-ctx.Done():
			return MediaResult{ExitCode: ExitInterrupted, ConvID: convID, Error: ctx.Err().Error()}
		case <-time.After(DefaultPollSec * time.Second):
		}
	}
	if time.Now().After(deadline) {
		return MediaResult{ExitCode: ExitTimeout, ConvID: convID, Error: fmt.Sprintf("media 等待超时（%.0f 分钟）", timeoutMin)}
	}

	dc, dr := e.RunHelperJSON(ctx, []string{"download-conv-media", "--conv-id", convID, "--out-dir", outDir}, e.helperCallTimeout())
	files := append([]string(nil), dr.DownloadedFiles...)
	if dc != 0 || (!dr.OK && len(files) == 0) {
		return MediaResult{ExitCode: firstNonZero(dc, ExitHelperError), ConvID: convID, OutDir: outDir, Files: files, Error: firstNonEmptyStr(dr.Error, "下载媒体失败")}
	}
	return MediaResult{ExitCode: ExitOK, ConvID: convID, OutDir: outDir, Files: files}
}

// RunHelperRawJSON runs an arbitrary helper command and returns its decoded JSON object.
func (e *Engine) RunHelperRawJSON(ctx context.Context, args []string, timeout time.Duration) (int, map[string]any, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	helper, err := e.EnsureHelperBinary()
	if err != nil {
		return ExitHelperError, nil, err
	}
	if timeout <= 0 {
		timeout = e.helperCallTimeout()
	}
	rctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(rctx, helper, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	runErr := cmd.Run()
	if ctxErr := rctx.Err(); ctxErr != nil {
		return ExitTimeout, nil, ctxErr
	}
	exitCode := 0
	if runErr != nil {
		var exitErr *exec.ExitError
		if ok := errorsAs(runErr, &exitErr); ok {
			exitCode = exitErr.ExitCode()
		} else {
			return ExitHelperError, nil, runErr
		}
	}
	raw := strings.TrimSpace(stdout.String())
	lines := strings.Split(raw, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		ln := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(ln, "{") || !strings.HasSuffix(ln, "}") {
			continue
		}
		var data map[string]any
		if json.Unmarshal([]byte(ln), &data) == nil {
			return exitCode, data, nil
		}
	}
	errMsg := strings.TrimSpace(stderr.String())
	if errMsg == "" {
		errMsg = raw
	}
	if errMsg == "" {
		errMsg = fmt.Sprintf("helper %s 无 JSON 输出（退出码 %d）", firstOrEmpty(args), exitCode)
	}
	return exitCode, nil, fmt.Errorf("%s", errMsg)
}

// ListHelper runs one of the full helper's list-* commands.
func (e *Engine) ListHelper(ctx context.Context, command string) (map[string]any, error) {
	code, data, err := e.RunHelperRawJSON(ctx, []string{command}, 30*time.Second)
	if err != nil {
		return nil, err
	}
	if code != 0 {
		return data, fmt.Errorf("helper %s 退出码 %d", command, code)
	}
	return data, nil
}

// ApproveAll runs the full helper's approve-all sweep.
func (e *Engine) ApproveAll(ctx context.Context, scope, policyPath string, dryRun bool) (map[string]any, error) {
	scope = strings.TrimSpace(scope)
	if scope == "" {
		scope = "managed"
	}
	args := []string{"approve-all", "--scope", scope, "--state-dir", e.StateDir()}
	if p := strings.TrimSpace(policyPath); p != "" {
		args = append(args, "--policy", configExpandPath(p))
	}
	if dryRun {
		args = append(args, "--dry-run")
	}
	code, data, err := e.RunHelperRawJSON(ctx, args, 35*time.Second)
	if err != nil {
		return data, err
	}
	if code != 0 {
		return data, fmt.Errorf("approve-all 退出码 %d", code)
	}
	return data, nil
}

func firstOrEmpty(args []string) string {
	if len(args) > 0 {
		return args[0]
	}
	return ""
}

func firstNonZero(v, fallback int) int {
	if v != 0 {
		return v
	}
	return fallback
}

func mustGetwd() string {
	wd, err := os.Getwd()
	if err != nil {
		return "."
	}
	return wd
}

func configExpandPath(path string) string {
	if strings.HasPrefix(path, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, strings.TrimPrefix(path, "~/"))
		}
	}
	if abs, err := filepath.Abs(path); err == nil {
		return abs
	}
	return path
}

func errorsAs(err error, target any) bool {
	switch t := target.(type) {
	case **exec.ExitError:
		if e, ok := err.(*exec.ExitError); ok {
			*t = e
			return true
		}
	}
	return false
}
