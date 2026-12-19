package colab

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/realchendahuang/AgyMate/internal/config"
)

const (
	minColabCLIMaj   = 0
	minColabCLIMin   = 8
	minColabCLIPatch = 1
)

var (
	sessionNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	authPromptRe  = regexp.MustCompile(`(?i)(to authorize colab-cli|please sign in|visit this url to authorize|colab login)`)
	proxyRegionRe = regexp.MustCompile(`\b((?:us|europe|asia|northamerica|southamerica|australia|me)-[a-z]+[0-9])\b`)
)

func hostHomeDir() string {
	if h := strings.TrimSpace(config.HostHomeDir()); h != "" {
		return h
	}
	h, _ := os.UserHomeDir()
	return h
}

// CLIStatus describes local readiness of google-colab-cli (>=0.8.1), ssh, and ed25519/ecdsa key.
type CLIStatus struct {
	ColabInstalled bool   `json:"colabInstalled"`
	ColabPath      string `json:"colabPath,omitempty"`
	ColabVersion   string `json:"colabVersion,omitempty"`
	VersionOK      bool   `json:"versionOk"`
	PythonPath     string `json:"pythonPath,omitempty"`
	SSHInstalled   bool   `json:"sshInstalled"`
	SSHPath        string `json:"sshPath,omitempty"`
	SSHKeyReady    bool   `json:"sshKeyReady"`
	SSHKeyPath     string `json:"sshKeyPath,omitempty"`
	InstallHint    string `json:"installHint,omitempty"`
	Ready          bool   `json:"ready"`
	Error          string `json:"error,omitempty"`
	CheckedAt      int64  `json:"checkedAt"`
}

// CLISessionRecord maps records stored in google-colab-cli's per-account state file or `colab sessions --json`.
type CLISessionRecord struct {
	Name        string `json:"name"`
	Endpoint    string `json:"endpoint"`
	Accelerator string `json:"accelerator"`
	Variant     string `json:"variant"`
	Shape       string `json:"shape"`
	ProxyURL    string `json:"proxy_url,omitempty"`
	Region      string `json:"region,omitempty"`
}

// CLIDriver wraps `google-colab-cli` with per-account `--config` isolation, auth-prompt protection,
// and clean subprocess execution.
type CLIDriver struct {
	colabPathOverride string
	pythonOverride    string
	sshOverride       string
	stateDir          string
}

// DefaultWorkbenchDir returns ~/.local/share/agymate/colab.
func DefaultWorkbenchDir() string {
	return filepath.Join(filepath.Dir(config.StatePath()), "colab")
}

// NewCLIDriver constructs a CLIDriver rooted at stateDir (or DefaultWorkbenchDir if empty).
func NewCLIDriver(stateDir string) *CLIDriver {
	if strings.TrimSpace(stateDir) == "" {
		stateDir = DefaultWorkbenchDir()
	}
	return &CLIDriver{stateDir: stateDir}
}

// AccountStatePath returns the isolated google-colab-cli `--config` state file for an account
// (preventing `colab sessions` from pruning another account's records).
func (d *CLIDriver) AccountStatePath(account string) string {
	acct := strings.ToLower(strings.TrimSpace(account))
	if acct == "" {
		acct = "default"
	}
	var b strings.Builder
	for _, r := range acct {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	return filepath.Join(d.stateDir, "accounts", b.String()+".state.json")
}

// FindColabBinary discovers `google-colab-cli`'s `colab` binary.
func (d *CLIDriver) FindColabBinary() string {
	if strings.TrimSpace(d.colabPathOverride) != "" {
		return d.colabPathOverride
	}
	if p, err := exec.LookPath("colab"); err == nil && p != "" {
		return p
	}
	home := hostHomeDir()
	var cands []string
	if runtime.GOOS == "windows" {
		if home != "" {
			cands = append(cands,
				filepath.Join(home, ".local", "bin", "colab.exe"),
				filepath.Join(home, "AppData", "Roaming", "Python", "Scripts", "colab.exe"),
			)
		}
	} else {
		if home != "" {
			cands = append(cands,
				filepath.Join(home, ".local", "bin", "colab"),
				filepath.Join(home, ".cargo", "bin", "colab"),
				filepath.Join(home, ".uv", "tools", "google-colab-cli", "bin", "colab"),
			)
		}
		cands = append(cands, "/opt/homebrew/bin/colab", "/usr/local/bin/colab", "/usr/bin/colab")
	}
	for _, c := range cands {
		if info, err := os.Stat(c); err == nil && !info.IsDir() {
			return c
		}
	}
	return ""
}

// FindColabPython resolves the exact Python interpreter that owns `colab_cli` (by reading the `colab`
// script shebang first, matching colab-playground's proxy_guard contract).
func (d *CLIDriver) FindColabPython(colabBin string) string {
	if strings.TrimSpace(d.pythonOverride) != "" {
		return d.pythonOverride
	}
	if colabBin != "" {
		if f, err := os.Open(colabBin); err == nil {
			sc := bufio.NewScanner(f)
			if sc.Scan() {
				line := strings.TrimSpace(sc.Text())
				if strings.HasPrefix(line, "#!") {
					shebang := strings.TrimSpace(strings.TrimPrefix(line, "#!"))
					parts := strings.Fields(shebang)
					if len(parts) > 0 {
						cand := parts[0]
						if filepath.Base(cand) == "env" && len(parts) > 1 {
							if resolved, err := exec.LookPath(parts[1]); err == nil {
								f.Close()
								return resolved
							}
						} else if info, err := os.Stat(cand); err == nil && !info.IsDir() {
							f.Close()
							return cand
						}
					}
				}
			}
			f.Close()
		}
	}
	for _, name := range []string{"python3", "python"} {
		if p, err := exec.LookPath(name); err == nil && p != "" {
			return p
		}
	}
	return ""
}

// FindSSHBinary finds the system `ssh` client.
func (d *CLIDriver) FindSSHBinary() string {
	if strings.TrimSpace(d.sshOverride) != "" {
		return d.sshOverride
	}
	if p, err := exec.LookPath("ssh"); err == nil && p != "" {
		return p
	}
	if runtime.GOOS != "windows" {
		for _, c := range []string{"/usr/bin/ssh", "/opt/homebrew/bin/ssh"} {
			if info, err := os.Stat(c); err == nil && !info.IsDir() {
				return c
			}
		}
	}
	return ""
}

// FindSupportedSSHKey locates an ed25519 or ecdsa private key (Colab runtime SSH rejects RSA keys).
func FindSupportedSSHKey() string {
	home := hostHomeDir()
	if home == "" {
		return ""
	}
	for _, name := range []string{"id_ed25519", "id_ecdsa"} {
		p := filepath.Join(home, ".ssh", name)
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p
		}
	}
	return ""
}

// EnsureSupportedSSHKey creates ~/.ssh/id_ed25519 (no passphrase) if neither ed25519 nor ecdsa exists.
func EnsureSupportedSSHKey(ctx context.Context) (string, error) {
	if existing := FindSupportedSSHKey(); existing != "" {
		return existing, nil
	}
	keygen, err := exec.LookPath("ssh-keygen")
	if err != nil {
		return "", errors.New("未找到 ~/.ssh/id_ed25519 且系统缺少 ssh-keygen（Colab SSH 仅支持 ed25519/ecdsa，不接受 RSA）")
	}
	home := hostHomeDir()
	if home == "" {
		return "", errors.New("无法解析用户主目录以创建 SSH 密钥")
	}
	sshDir := filepath.Join(home, ".ssh")
	if err := os.MkdirAll(sshDir, 0o700); err != nil {
		return "", err
	}
	keyPath := filepath.Join(sshDir, "id_ed25519")
	tctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(tctx, keygen, "-t", "ed25519", "-N", "", "-f", keyPath, "-C", "agymate-colab")
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("自动生成 ed25519 SSH 密钥失败：%s (%w)", strings.TrimSpace(string(out)), err)
	}
	return keyPath, nil
}

// CheckCLI checks google-colab-cli (>=0.8.1), Python interpreter, SSH, and ed25519/ecdsa key readiness.
func (d *CLIDriver) CheckCLI(ctx context.Context) CLIStatus {
	st := CLIStatus{
		InstallHint: "uv tool install 'google-colab-cli>=0.8.1'  # 或 pipx install 'google-colab-cli>=0.8.1'",
		CheckedAt:   time.Now().Unix(),
	}
	bin := d.FindColabBinary()
	if bin != "" {
		st.ColabInstalled = true
		st.ColabPath = bin
		st.PythonPath = d.FindColabPython(bin)
		tctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		out, err := exec.CommandContext(tctx, bin, "version").CombinedOutput()
		cancel()
		verRaw := string(out)
		if err != nil && st.PythonPath != "" {
			pctx, pcancel := context.WithTimeout(ctx, 5*time.Second)
			if pout, perr := exec.CommandContext(pctx, st.PythonPath, "-c", "import importlib.metadata; print(importlib.metadata.version('google-colab-cli'))").CombinedOutput(); perr == nil {
				verRaw = string(pout)
				err = nil
			}
			pcancel()
		}
		if err == nil {
			ver, ok := ParseSemverAtLeast(verRaw, minColabCLIMaj, minColabCLIMin, minColabCLIPatch)
			st.ColabVersion = ver
			st.VersionOK = ok
			if !ok {
				st.Error = fmt.Sprintf("google-colab-cli 版本过旧 (%s)，需升级至 >= 0.8.1 以修复 SSH WebSocket 403 问题（运行 `uv tool install -U google-colab-cli`）", ver)
			}
		} else {
			st.Error = fmt.Sprintf("读取 colab version 失败：%s", strings.TrimSpace(verRaw))
		}
	} else {
		st.Error = "未安装 google-colab-cli（运行 `uv tool install 'google-colab-cli>=0.8.1'` 后执行 `colab login` 即可开通云算力部署）"
	}

	sshBin := d.FindSSHBinary()
	st.SSHInstalled = sshBin != ""
	st.SSHPath = sshBin

	keyPath := FindSupportedSSHKey()
	st.SSHKeyReady = keyPath != ""
	st.SSHKeyPath = keyPath

	st.Ready = st.ColabInstalled && st.VersionOK && st.SSHInstalled && st.PythonPath != ""
	return st
}

// ValidateSessionName checks that a Colab CLI session name is safe for CLI args and SSH ProxyCommand.
func ValidateSessionName(name string) error {
	if !sessionNameRe.MatchString(strings.TrimSpace(name)) {
		return fmt.Errorf("无效的会话名 %q（仅允许字母/数字/._-，长度 1~64）", name)
	}
	return nil
}

// NormalizeGPU validates and canonicalizes a requested accelerator string.
func NormalizeGPU(gpu string) (string, error) {
	u := strings.ToUpper(strings.TrimSpace(gpu))
	switch u {
	case "", "T4":
		return "T4", nil
	case "L4", "A100", "H100", "G4", "V2-8", "V5E-1", "V6E-1", "CPU":
		return u, nil
	default:
		return "", fmt.Errorf("不支持的加速卡类型 %q（可选：T4 / L4 / A100 / H100 / G4 / CPU）", gpu)
	}
}

// ValidateHighMemForGPU enforces Google Colab's shape rule (G4 and H100 reject --high-mem).
func ValidateHighMemForGPU(gpu string, highMem bool) error {
	if !highMem {
		return nil
	}
	u := strings.ToUpper(strings.TrimSpace(gpu))
	if u == "G4" || u == "H100" {
		return fmt.Errorf("%s 不支持 --high-mem 选项，请关闭高内存开关后重试", u)
	}
	return nil
}

// RunColab runs a google-colab-cli subcommand with isolated per-account `--config <stateFile>`.
func (d *CLIDriver) RunColab(ctx context.Context, stateFile string, timeout time.Duration, args ...string) (string, string, error) {
	return d.RunColabWithStdin(ctx, stateFile, timeout, "", args...)
}

// RunColabWithStdin runs a google-colab-cli subcommand, optionally piping stdinText (used by `colab exec`).
func (d *CLIDriver) RunColabWithStdin(ctx context.Context, stateFile string, timeout time.Duration, stdinText string, args ...string) (string, string, error) {
	bin := d.FindColabBinary()
	if bin == "" {
		return "", "", errors.New("未找到 google-colab-cli (`colab`)，请先安装 `google-colab-cli>=0.8.1`")
	}
	if stateFile != "" {
		if err := os.MkdirAll(filepath.Dir(stateFile), 0o700); err != nil {
			return "", "", err
		}
	}
	fullArgs := make([]string, 0, len(args)+2)
	if stateFile != "" {
		fullArgs = append(fullArgs, "--config", stateFile)
	}
	fullArgs = append(fullArgs, args...)

	if timeout <= 0 {
		timeout = 90 * time.Second
	}
	tctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(tctx, bin, fullArgs...)
	if stdinText != "" {
		cmd.Stdin = strings.NewReader(stdinText)
	} else {
		cmd.Stdin = nil
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	outStr := stdout.String()
	errStr := stderr.String()
	if err != nil {
		combined := outStr + "\n" + errStr
		if authPromptRe.MatchString(combined) {
			return outStr, errStr, errors.New("google-colab-cli 尚未登录或凭证已过期，请在终端执行 `colab login` 完成授权")
		}
		msg := strings.TrimSpace(errStr)
		if msg == "" {
			msg = strings.TrimSpace(outStr)
		}
		if msg == "" {
			msg = err.Error()
		}
		return outStr, errStr, fmt.Errorf("colab %s 失败：%s", strings.Join(args, " "), msg)
	}
	return outStr, errStr, nil
}

// NewSession allocates a named Colab runtime via `colab new`.
func (d *CLIDriver) NewSession(ctx context.Context, stateFile, name, gpu string, highMem bool) error {
	if err := ValidateSessionName(name); err != nil {
		return err
	}
	normGPU, err := NormalizeGPU(gpu)
	if err != nil {
		return err
	}
	if err := ValidateHighMemForGPU(normGPU, highMem); err != nil {
		return err
	}
	args := []string{"new", "-s", name}
	if normGPU != "CPU" {
		args = append(args, "--gpu", normGPU)
	}
	if highMem && normGPU != "L4" {
		args = append(args, "--high-mem")
	}
	_, _, err = d.RunColab(ctx, stateFile, 120*time.Second, args...)
	return err
}

// ExecPython executes a Python snippet inside the runtime's Jupyter kernel via `colab exec` (piped over stdin).
func (d *CLIDriver) ExecPython(ctx context.Context, stateFile, name, code string, timeout time.Duration) (string, error) {
	if err := ValidateSessionName(name); err != nil {
		return "", err
	}
	if timeout <= 0 {
		timeout = 45 * time.Second
	}
	timeoutSec := fmt.Sprintf("%.0f", timeout.Seconds())
	out, _, err := d.RunColabWithStdin(ctx, stateFile, timeout+10*time.Second, code, "exec", "-s", name, "--timeout", timeoutSec)
	return out, err
}

// StopSession terminates a named Colab runtime via `colab stop -s <name>`.
func (d *CLIDriver) StopSession(ctx context.Context, stateFile, name string) error {
	if err := ValidateSessionName(name); err != nil {
		return err
	}
	_, _, err := d.RunColab(ctx, stateFile, 45*time.Second, "stop", "-s", name)
	return err
}

// ReadStateFileSession looks up a session record directly from google-colab-cli's state JSON
// (fast, zero-network read used by proxy_guard / region extraction).
func ReadStateFileSession(stateFile, name string) (*CLISessionRecord, bool) {
	raw, err := os.ReadFile(stateFile)
	if err != nil {
		return nil, false
	}
	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil {
		return nil, false
	}
	sessionsMap, ok := root["sessions"].(map[string]any)
	if !ok {
		return nil, false
	}
	entry, ok := sessionsMap[name].(map[string]any)
	if !ok {
		return nil, false
	}
	rec := &CLISessionRecord{
		Name:        name,
		Endpoint:    strVal(entry["endpoint"]),
		Accelerator: strVal(entry["accelerator"]),
		Variant:     strVal(entry["variant"]),
		Shape:       strVal(entry["shape"]),
		ProxyURL:    strVal(entry["proxy_url"]),
	}
	if rec.ProxyURL == "" {
		if p, ok := entry["proxy_info"].(map[string]any); ok {
			rec.ProxyURL = strVal(p["url"])
		}
	}
	rec.Region = extractRegionFromProxyURL(rec.ProxyURL)
	return rec, true
}

func strVal(v any) string {
	if s, ok := v.(string); ok {
		return strings.TrimSpace(s)
	}
	return ""
}

func extractRegionFromProxyURL(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return ""
	}
	// Colab proxy URLs often embed zone/region fragments like us-central1, asia-east1, europe-west4.
	if m := proxyRegionRe.FindStringSubmatch(s); len(m) >= 2 {
		return m[1]
	}
	return ""
}
