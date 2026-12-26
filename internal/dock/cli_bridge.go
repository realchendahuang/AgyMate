package dock

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	defaultCLIBridgeTimeout        = 30 * time.Second
	defaultCLIBridgeMaxOutputBytes = 256 * 1024
	maxSteerMessageRunes           = 4000
)

var (
	validTaskIDRe = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)
	validRecipeRe = regexp.MustCompile(`^[a-z0-9-]{1,64}$`)

	allowedGuardianModes = map[string]struct{}{
		"strict":   {},
		"balanced": {},
		"auto":     {},
		"off":      {},
		"all":      {},
		"managed":  {},
		"pause":    {},
	}
)

// CLIExecFunc executes a command with explicit argument array (never via shell interpolation).
type CLIExecFunc func(ctx context.Context, bin string, args []string) (stdout string, stderr string, exitCode int, err error)

// CLIActionResult holds the structured result of a CLIBridge command invocation.
type CLIActionResult struct {
	OK         bool   `json:"ok"`
	Command    string `json:"command"`
	ExitCode   int    `json:"exitCode"`
	Stdout     string `json:"stdout"`
	Stderr     string `json:"stderr"`
	Parsed     any    `json:"parsed,omitempty"`
	DurationMs int64  `json:"durationMs"`
}

// CLIBridge provides a safe, strictly-validated control plane over the local geminidock CLI toolchain.
type CLIBridge struct {
	BinDir         string
	ExecFn         CLIExecFunc
	Timeout        time.Duration
	MaxOutputBytes int
	LookPathFn     func(string) (string, error)
	HomeDirFn      func() string
}

// NewCLIBridge constructs a CLIBridge with safe default timeout and output caps.
func NewCLIBridge(binDir string) *CLIBridge {
	return &CLIBridge{
		BinDir:         strings.TrimSpace(binDir),
		Timeout:        defaultCLIBridgeTimeout,
		MaxOutputBytes: defaultCLIBridgeMaxOutputBytes,
		LookPathFn:     exec.LookPath,
		HomeDirFn:      hostHome,
	}
}

// ToolchainStatus probes the local geminidock CLI toolchain binaries.
func (b *CLIBridge) ToolchainStatus() FleetToolchain {
	home := b.homeDir()
	lookPath := b.lookPath
	if b.BinDir != "" {
		return probeToolchain(home, lookPath, b.BinDir)
	}
	return probeToolchain(home, lookPath)
}

// GuardianStatus runs `geminidock guardian status --json` and parses the JSON object response.
func (b *CLIBridge) GuardianStatus(ctx context.Context) (map[string]any, error) {
	return b.runJSONMap(ctx, "geminidock", []string{"guardian", "status", "--json"})
}

// GuardianInstall runs `geminidock guardian install [--dry-run] --json`.
func (b *CLIBridge) GuardianInstall(ctx context.Context, dryRun bool) (CLIActionResult, error) {
	args := []string{"guardian", "install"}
	if dryRun {
		args = append(args, "--dry-run")
	}
	args = append(args, "--json")
	return b.runAction(ctx, "geminidock", args)
}

// GuardianUninstall runs `geminidock guardian uninstall [--dry-run] --json`.
func (b *CLIBridge) GuardianUninstall(ctx context.Context, dryRun bool) (CLIActionResult, error) {
	args := []string{"guardian", "uninstall"}
	if dryRun {
		args = append(args, "--dry-run")
	}
	args = append(args, "--json")
	return b.runAction(ctx, "geminidock", args)
}

// GuardianSetMode runs `geminidock guardian mode <mode> --json` after validating mode against the allowlist.
func (b *CLIBridge) GuardianSetMode(ctx context.Context, mode string) (CLIActionResult, error) {
	if err := ValidateGuardianMode(mode); err != nil {
		return CLIActionResult{OK: false, ExitCode: -1}, err
	}
	return b.runAction(ctx, "geminidock", []string{"guardian", "mode", mode, "--json"})
}

// GuardianApproveAll runs `geminidock guardian approve-all [--dry-run] --json`.
func (b *CLIBridge) GuardianApproveAll(ctx context.Context, dryRun bool) (CLIActionResult, error) {
	args := []string{"guardian", "approve-all"}
	if dryRun {
		args = append(args, "--dry-run")
	}
	args = append(args, "--json")
	return b.runAction(ctx, "geminidock", args)
}

// RunGC runs `geminidock gc --max-age-hours <h> --keep <k> [--dry-run] --json`.
func (b *CLIBridge) RunGC(ctx context.Context, maxAgeHours, keep int, dryRun bool) (CLIActionResult, error) {
	if maxAgeHours < 0 {
		return CLIActionResult{OK: false, ExitCode: -1}, fmt.Errorf("invalid maxAgeHours %d: must be >= 0", maxAgeHours)
	}
	if keep < 0 {
		return CLIActionResult{OK: false, ExitCode: -1}, fmt.Errorf("invalid keep %d: must be >= 0", keep)
	}
	args := []string{
		"gc",
		"--max-age-hours", strconv.Itoa(maxAgeHours),
		"--keep", strconv.Itoa(keep),
	}
	if dryRun {
		args = append(args, "--dry-run")
	}
	args = append(args, "--json")
	return b.runAction(ctx, "geminidock", args)
}

// NightshiftRecipes runs `geminidock nightshift recipes --json` and parses the JSON object response.
func (b *CLIBridge) NightshiftRecipes(ctx context.Context) (map[string]any, error) {
	return b.runJSONMap(ctx, "geminidock", []string{"nightshift", "recipes", "--json"})
}

// NightshiftRun runs `geminidock nightshift run --recipe <recipe> [--dry-run] --json`.
func (b *CLIBridge) NightshiftRun(ctx context.Context, recipe string, dryRun bool) (CLIActionResult, error) {
	if err := ValidateRecipe(recipe); err != nil {
		return CLIActionResult{OK: false, ExitCode: -1}, err
	}
	args := []string{"nightshift", "run", "--recipe", recipe}
	if dryRun {
		args = append(args, "--dry-run")
	}
	args = append(args, "--json")
	return b.runAction(ctx, "geminidock", args)
}

// CancelTask runs `geminidock cancel <taskID>`.
func (b *CLIBridge) CancelTask(ctx context.Context, taskID string) (CLIActionResult, error) {
	if err := ValidateTaskID(taskID); err != nil {
		return CLIActionResult{OK: false, ExitCode: -1}, err
	}
	return b.runAction(ctx, "geminidock", []string{"cancel", taskID})
}

// SteerTask runs `geminidock steer --task <taskID> --msg <msg>`.
func (b *CLIBridge) SteerTask(ctx context.Context, taskID, msg string) (CLIActionResult, error) {
	if err := ValidateTaskID(taskID); err != nil {
		return CLIActionResult{OK: false, ExitCode: -1}, err
	}
	if err := ValidateSteerMessage(msg); err != nil {
		return CLIActionResult{OK: false, ExitCode: -1}, err
	}
	return b.runAction(ctx, "geminidock", []string{"steer", "--task", taskID, "--msg", msg})
}

// SwarmStatus runs `geminidock-swarm status <runID|latest> --json` and parses the JSON object response.
func (b *CLIBridge) SwarmStatus(ctx context.Context, runID string) (map[string]any, error) {
	target := strings.TrimSpace(runID)
	if target == "" {
		target = "latest"
	} else if err := ValidateTaskID(target); err != nil {
		return nil, fmt.Errorf("invalid runID: %w", err)
	}
	return b.runJSONMap(ctx, "geminidock-swarm", []string{"status", target, "--json"})
}

// ValidateTaskID validates taskID / runID against the strict allowlist.
func ValidateTaskID(taskID string) error {
	if !validTaskIDRe.MatchString(taskID) {
		return fmt.Errorf("invalid taskID %q: must match ^[A-Za-z0-9._-]{1,128}$", taskID)
	}
	if taskID == "." || taskID == ".." || strings.HasPrefix(taskID, "-") {
		return fmt.Errorf("invalid taskID %q: leading dash or relative path segment not allowed", taskID)
	}
	return nil
}

// ValidateGuardianMode validates a Guardian mode value against the strict allowlist.
func ValidateGuardianMode(mode string) error {
	if _, ok := allowedGuardianModes[mode]; !ok {
		return fmt.Errorf("invalid guardian mode %q", mode)
	}
	return nil
}

// ValidateRecipe validates a Nightshift recipe name against the strict allowlist.
func ValidateRecipe(recipe string) error {
	if !validRecipeRe.MatchString(recipe) {
		return fmt.Errorf("invalid recipe %q: must match ^[a-z0-9-]{1,64}$", recipe)
	}
	if strings.HasPrefix(recipe, "-") {
		return fmt.Errorf("invalid recipe %q: leading dash not allowed", recipe)
	}
	return nil
}

// ValidateSteerMessage validates a steer message for non-emptiness, length <= 4000 runes, and absence of NUL bytes.
func ValidateSteerMessage(msg string) error {
	if strings.TrimSpace(msg) == "" {
		return errors.New("steer message must not be empty")
	}
	if strings.ContainsRune(msg, '\x00') {
		return errors.New("steer message must not contain NUL bytes")
	}
	if utf8.RuneCountInString(msg) > maxSteerMessageRunes {
		return fmt.Errorf("steer message exceeds maximum length of %d characters", maxSteerMessageRunes)
	}
	return nil
}

func (b *CLIBridge) homeDir() string {
	if b.HomeDirFn != nil {
		return b.HomeDirFn()
	}
	return hostHome()
}

func (b *CLIBridge) lookPath(file string) (string, error) {
	if b.LookPathFn != nil {
		return b.LookPathFn(file)
	}
	return exec.LookPath(file)
}

func (b *CLIBridge) timeout() time.Duration {
	if b.Timeout > 0 {
		return b.Timeout
	}
	return defaultCLIBridgeTimeout
}

func (b *CLIBridge) maxOutputBytes() int {
	if b.MaxOutputBytes > 0 {
		return b.MaxOutputBytes
	}
	return defaultCLIBridgeMaxOutputBytes
}

func (b *CLIBridge) resolveBinary(cmdName string) string {
	tc := b.ToolchainStatus()
	if p := tc.Commands[cmdName]; p != "" {
		return p
	}
	return ""
}

func (b *CLIBridge) runJSONMap(ctx context.Context, cmdName string, args []string) (map[string]any, error) {
	res, err := b.runAction(ctx, cmdName, args)
	if err != nil {
		return nil, err
	}
	if res.ExitCode != 0 {
		msg := strings.TrimSpace(res.Stderr)
		if msg == "" {
			msg = strings.TrimSpace(res.Stdout)
		}
		return nil, fmt.Errorf("%s exited with code %d: %s", cmdName, res.ExitCode, msg)
	}
	trimmed := strings.TrimSpace(res.Stdout)
	if trimmed == "" {
		return nil, fmt.Errorf("%s returned empty JSON output", cmdName)
	}
	var out map[string]any
	if jerr := json.Unmarshal([]byte(trimmed), &out); jerr != nil {
		return nil, fmt.Errorf("failed to parse %s JSON output: %w", cmdName, jerr)
	}
	if out == nil {
		return nil, fmt.Errorf("%s returned null JSON object", cmdName)
	}
	return out, nil
}

func (b *CLIBridge) runAction(ctx context.Context, cmdName string, args []string) (CLIActionResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	runCtx, cancel := context.WithTimeout(ctx, b.timeout())
	defer cancel()

	bin := b.resolveBinary(cmdName)
	if bin == "" {
		if b.ExecFn == nil {
			return CLIActionResult{
				OK:       false,
				Command:  formatCommandDisplay(cmdName, args),
				ExitCode: -1,
			}, fmt.Errorf("command %q not found in PATH or geminidock bin directories", cmdName)
		}
		bin = cmdName
	}

	displayCmd := formatCommandDisplay(cmdName, args)
	start := time.Now()
	var (
		stdout   string
		stderr   string
		exitCode int
		execErr  error
	)
	if b.ExecFn != nil {
		stdout, stderr, exitCode, execErr = b.ExecFn(runCtx, bin, args)
		stdout = truncateBytes(stdout, b.maxOutputBytes())
		stderr = truncateBytes(stderr, b.maxOutputBytes())
	} else {
		stdout, stderr, exitCode, execErr = b.defaultExec(runCtx, bin, args)
	}
	durMs := time.Since(start).Milliseconds()

	res := CLIActionResult{
		OK:         execErr == nil && exitCode == 0,
		Command:    displayCmd,
		ExitCode:   exitCode,
		Stdout:     stdout,
		Stderr:     stderr,
		DurationMs: durMs,
	}

	if trimmed := strings.TrimSpace(stdout); trimmed != "" {
		var parsed any
		if json.Unmarshal([]byte(trimmed), &parsed) == nil {
			res.Parsed = parsed
			if m, ok := parsed.(map[string]any); ok {
				if okVal, exists := m["ok"].(bool); exists && !okVal {
					res.OK = false
				}
			}
		}
	}

	if execErr != nil {
		return res, execErr
	}
	if exitCode != 0 {
		msg := strings.TrimSpace(stderr)
		if msg == "" {
			msg = strings.TrimSpace(stdout)
		}
		return res, fmt.Errorf("%s exited with code %d: %s", cmdName, exitCode, msg)
	}
	return res, nil
}

func (b *CLIBridge) defaultExec(ctx context.Context, bin string, args []string) (string, string, int, error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	var outBuf, errBuf limitedBuffer
	outBuf.limit = b.maxOutputBytes()
	errBuf.limit = b.maxOutputBytes()
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf

	err := cmd.Run()
	if err == nil {
		return outBuf.String(), errBuf.String(), 0, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return outBuf.String(), errBuf.String(), exitErr.ExitCode(), nil
	}
	return outBuf.String(), errBuf.String(), -1, err
}

func formatCommandDisplay(cmdName string, args []string) string {
	parts := make([]string, 0, len(args)+1)
	parts = append(parts, cmdName)
	parts = append(parts, args...)
	return strings.Join(parts, " ")
}

func truncateBytes(s string, limit int) string {
	if limit <= 0 || len(s) <= limit {
		return s
	}
	return s[:limit]
}

type limitedBuffer struct {
	buf   bytes.Buffer
	limit int
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	origLen := len(p)
	if l.limit <= 0 {
		return origLen, nil
	}
	rem := l.limit - l.buf.Len()
	if rem > 0 {
		if len(p) > rem {
			p = p[:rem]
		}
		_, _ = l.buf.Write(p)
	}
	return origLen, nil
}

func (l *limitedBuffer) String() string {
	return l.buf.String()
}
