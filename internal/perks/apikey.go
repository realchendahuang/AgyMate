package perks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/realchendahuang/AgyMate/internal/config"
)

const defaultGeminiAPIBase = "https://generativelanguage.googleapis.com"

var defaultGeminiAPIHTTPClient = &http.Client{Timeout: 10 * time.Second}

// DefaultKeyFilePath returns the local 0600 file path storing the user's GEMINI_API_KEY.
func DefaultKeyFilePath() string {
	return filepath.Join(filepath.Dir(config.ConfigPath()), "gemini_api_key")
}

// MaskAPIKey safely obscures an API key so raw secrets are never serialized to HTTP responses.
func MaskAPIKey(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if len(s) <= 8 {
		return strings.Repeat("*", len(s))
	}
	return s[:6] + "..." + s[len(s)-4:]
}

// ResolveAPIKey loads the active Gemini API key from environment variables or the local 0600 file.
func ResolveAPIKey(keyFilePath string) (key, source, envVar string) {
	if v := strings.TrimSpace(os.Getenv("GEMINI_API_KEY")); v != "" {
		return v, "env", "GEMINI_API_KEY"
	}
	if v := strings.TrimSpace(os.Getenv("GOOGLE_API_KEY")); v != "" {
		return v, "env", "GOOGLE_API_KEY"
	}
	if keyFilePath == "" {
		keyFilePath = DefaultKeyFilePath()
	}
	raw, err := os.ReadFile(keyFilePath)
	if err == nil {
		if v := strings.TrimSpace(string(raw)); v != "" {
			return v, "file", ""
		}
	}
	return "", "none", ""
}

// SaveAPIKey writes the user's Gemini API key atomically to keyFilePath with 0600 permissions.
func SaveAPIKey(keyFilePath, rawKey string) error {
	key := strings.TrimSpace(rawKey)
	if key == "" {
		return errors.New("API Key 不能为空")
	}
	if strings.ContainsAny(key, "\r\n\t ") {
		return errors.New("API Key 不应包含换行或空格")
	}
	if len(key) < 16 {
		return errors.New("API Key 长度过短，请粘贴完整的 AI Studio / Gemini API Key")
	}
	if keyFilePath == "" {
		keyFilePath = DefaultKeyFilePath()
	}
	dir := filepath.Dir(keyFilePath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("创建配置目录失败：%w", err)
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(keyFilePath)+".*.tmp")
	if err != nil {
		return fmt.Errorf("创建临时密钥文件失败：%w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("设置密钥文件权限失败：%w", err)
	}
	if _, err := tmp.Write([]byte(key + "\n")); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("写入临时密钥文件失败：%w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("刷新密钥文件失败：%w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("关闭临时密钥文件失败：%w", err)
	}
	if err := os.Rename(tmpPath, keyFilePath); err != nil {
		return fmt.Errorf("保存密钥文件失败：%w", err)
	}
	cleanup = false
	return nil
}

// ClearAPIKey deletes the locally saved Gemini API key file if present.
func ClearAPIKey(keyFilePath string) error {
	if keyFilePath == "" {
		keyFilePath = DefaultKeyFilePath()
	}
	err := os.Remove(keyFilePath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// VerifyAPIKey validates a Gemini API key locally by calling GET /v1beta/models?pageSize=50
// using the x-goog-api-key header (never uploading or logging the secret).
func VerifyAPIKey(ctx context.Context, rawKey, source, envVar, baseURL string, hc *http.Client) APIKeyStatus {
	key := strings.TrimSpace(rawKey)
	st := APIKeyStatus{
		Configured: key != "",
		Source:     source,
		EnvVarName: envVar,
		Masked:     MaskAPIKey(key),
		VerifiedAt: time.Now().Unix(),
	}
	if key == "" {
		st.Source = "none"
		st.Error = "尚未配置 GEMINI_API_KEY（可在本页保存至本地 0600 文件或导出到环境变量）"
		return st
	}
	if strings.TrimSpace(baseURL) == "" {
		baseURL = defaultGeminiAPIBase
	}
	if hc == nil {
		hc = defaultGeminiAPIHTTPClient
	}

	endpoint := strings.TrimRight(baseURL, "/") + "/v1beta/models?pageSize=50"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		st.Error = err.Error()
		return st
	}
	req.Header.Set("x-goog-api-key", key)
	req.Header.Set("Accept", "application/json")

	t0 := time.Now()
	resp, err := hc.Do(req)
	st.LatencyMs = time.Since(t0).Milliseconds()
	if err != nil {
		st.Error = fmt.Sprintf("网络探测失败（请检查代理或网络）：%s", compactErr(err))
		return st
	}
	defer resp.Body.Close()

	body, rerr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if rerr != nil {
		st.Error = fmt.Sprintf("读取模型列表响应失败：%v", rerr)
		return st
	}
	if resp.StatusCode != http.StatusOK {
		var errPayload struct {
			Error struct {
				Message string `json:"message"`
				Status  string `json:"status"`
			} `json:"error"`
		}
		if json.Unmarshal(body, &errPayload) == nil && errPayload.Error.Message != "" {
			st.Error = fmt.Sprintf("HTTP %d (%s): %s", resp.StatusCode, errPayload.Error.Status, errPayload.Error.Message)
		} else {
			st.Error = fmt.Sprintf("HTTP %d: API Key 验活未通过", resp.StatusCode)
		}
		return st
	}

	var payload struct {
		Models []struct {
			Name                       string   `json:"name"`
			DisplayName                string   `json:"displayName"`
			SupportedGenerationMethods []string `json:"supportedGenerationMethods"`
		} `json:"models"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		st.Error = "解析模型列表响应失败：" + err.Error()
		return st
	}

	st.Verified = true
	st.ModelCount = len(payload.Models)
	var priority, others []string
	for _, m := range payload.Models {
		short := strings.TrimPrefix(strings.TrimSpace(m.Name), "models/")
		if short == "" {
			continue
		}
		low := strings.ToLower(short)
		if strings.Contains(low, "gemini-2.5") || strings.Contains(low, "gemini-3") || strings.Contains(low, "gemini-4") || strings.Contains(low, "pro") {
			st.HasFrontierModel = true
			priority = append(priority, short)
		} else if strings.Contains(low, "gemini") || strings.Contains(low, "veo") || strings.Contains(low, "imagen") {
			others = append(others, short)
		}
	}
	sort.Strings(priority)
	sort.Strings(others)
	combined := append(priority, others...)
	if len(combined) > 8 {
		combined = combined[:8]
	}
	st.SampleModels = combined
	return st
}

// BuildExportSnippets generates copy-ready configuration snippets for common CLI/IDE/SDK consumers.
// Snippets reference the local 0600 key file or placeholder rather than exposing raw secrets.
func BuildExportSnippets(keyFilePath string, st APIKeyStatus) []ExportSnippet {
	if keyFilePath == "" {
		keyFilePath = DefaultKeyFilePath()
	}
	keyExpr := `"YOUR_GEMINI_API_KEY"`
	zshExport := `export GEMINI_API_KEY="YOUR_GEMINI_API_KEY"`
	if st.Source == "file" {
		quotedPath := "'" + strings.ReplaceAll(keyFilePath, "'", "'\\''") + "'"
		keyExpr = fmt.Sprintf(`"$(cat %s)"`, quotedPath)
		zshExport = fmt.Sprintf(`export GEMINI_API_KEY="$(cat %s)"`, quotedPath)
	} else if st.Source == "env" && st.EnvVarName != "" {
		keyExpr = fmt.Sprintf(`"$%s"`, st.EnvVarName)
		zshExport = fmt.Sprintf(`export GEMINI_API_KEY="$%s"`, st.EnvVarName)
	}

	return []ExportSnippet{
		{
			ID:          "zsh",
			Label:       "Shell / ~/.zshrc",
			Description: "将本地 0600 密钥注入当前终端与所有支持 GEMINI_API_KEY 的工具",
			Language:    "bash",
			Content:     zshExport + "\nexport GOOGLE_API_KEY=\"$GEMINI_API_KEY\"",
		},
		{
			ID:          "openai-compat",
			Label:       "OpenAI 兼容端点",
			Description: "直接挂载到 OpenCode / Cursor / Cherry Studio / OpenAI SDK，优先消耗每月 GCP 赠金",
			Language:    "bash",
			Content: fmt.Sprintf(
				"export OPENAI_BASE_URL=\"https://generativelanguage.googleapis.com/v1beta/openai/\"\nexport OPENAI_API_KEY=%s\n# 推荐测试模型: gemini-2.5-pro / gemini-2.5-flash",
				keyExpr,
			),
		},
		{
			ID:          "gemini-cli",
			Label:       "Gemini CLI",
			Description: "走 API Key 按需计费通道（优先消耗每月 GCP 赠金），突破默认免费速率上限",
			Language:    "bash",
			Content:     zshExport + "\ngemini -m gemini-2.5-pro",
		},
		{
			ID:          "pi-opencode",
			Label:       "Pi / OpenCode",
			Description: "配合 Google AI Ultra 独立第三方代理额度池或直接走 Gemini Developer API",
			Language:    "bash",
			Content: fmt.Sprintf(
				"%s\n# Pi Agent (Google provider)\npi --provider google --model gemini-2.5-pro\n# OpenCode\nopencode",
				zshExport,
			),
		},
		{
			ID:          "dotenv",
			Label:       ".env 模板",
			Description: "项目根目录 .env 配置片段（请勿提交到 Git）",
			Language:    "dotenv",
			Content:     "GEMINI_API_KEY=YOUR_GEMINI_API_KEY\nGEMINI_OPENAI_BASE_URL=https://generativelanguage.googleapis.com/v1beta/openai/",
		},
	}
}
