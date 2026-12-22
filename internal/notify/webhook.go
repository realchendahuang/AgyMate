package notify

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/realchendahuang/AgyMate/internal/config"
)

var htmlTagRe = regexp.MustCompile(`<[^>]+>`)

// PlainTextFromHTML strips Telegram-style HTML tags into clean plain text for webhook targets.
func PlainTextFromHTML(messageHTML string) string {
	stripped := htmlTagRe.ReplaceAllString(messageHTML, "")
	return strings.TrimSpace(html.UnescapeString(stripped))
}

func hostMatchesDomain(host, domain string) bool {
	return host == domain || strings.HasSuffix(host, "."+domain)
}

// DetectWebhookFormat resolves "auto" into a concrete provider format based on webhook URL host.
func DetectWebhookFormat(rawURL, configured string) string {
	fmtName := config.NormalizeWebhookFormat(configured)
	if fmtName != "auto" {
		return fmtName
	}
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return "generic"
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	switch {
	case hostMatchesDomain(host, "discord.com") || hostMatchesDomain(host, "discordapp.com"):
		return "discord"
	case hostMatchesDomain(host, "hooks.slack.com"):
		return "slack"
	case hostMatchesDomain(host, "feishu.cn") || hostMatchesDomain(host, "larksuite.com"):
		return "feishu"
	case hostMatchesDomain(host, "oapi.dingtalk.com"):
		return "dingtalk"
	case hostMatchesDomain(host, "qyapi.weixin.qq.com"):
		return "wecom"
	case hostMatchesDomain(host, "api.day.app"):
		return "bark"
	default:
		return "generic"
	}
}

func isBlockedWebhookIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if v4 := ip.To4(); v4 != nil {
		// Carrier-grade NAT (RFC 6598): 100.64.0.0/10
		if v4[0] == 100 && v4[1] >= 64 && v4[1] <= 127 {
			return true
		}
		ip = v4
	}
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified()
}

func resolveAndCheckWebhookHost(ctx context.Context, host string) ([]net.IPAddr, error) {
	if ip := net.ParseIP(host); ip != nil {
		if isBlockedWebhookIP(ip) {
			return nil, fmt.Errorf("Webhook URL 不允许指向回环、私网或受限地址: %s", host)
		}
		return []net.IPAddr{{IP: ip}}, nil
	}
	lookupCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	ips, err := net.DefaultResolver.LookupIPAddr(lookupCtx, host)
	if err != nil {
		return nil, fmt.Errorf("Webhook URL 域名解析失败 (%s): %w", host, err)
	}
	if len(ips) == 0 {
		return nil, fmt.Errorf("Webhook URL 域名未解析到有效地址: %s", host)
	}
	for _, addr := range ips {
		if isBlockedWebhookIP(addr.IP) {
			return nil, fmt.Errorf("Webhook URL 解析到受限地址 (%s)", addr.IP.String())
		}
	}
	return ips, nil
}

func validateWebhookURL(ctx context.Context, rawURL string, allowLoopback bool) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("Webhook URL 格式无效（仅支持 http:// 或 https://）")
	}
	if allowLoopback {
		return u, nil
	}
	host := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(u.Hostname()), "."))
	if host == "" {
		return nil, fmt.Errorf("Webhook URL 缺少主机名")
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") || host == "metadata.google.internal" {
		return nil, fmt.Errorf("Webhook URL 不允许指向本机或内网元数据地址: %s", host)
	}
	if _, err := resolveAndCheckWebhookHost(ctx, host); err != nil {
		return nil, err
	}
	return u, nil
}

var (
	safeWebhookTransportOnce sync.Once
	safeWebhookTransport     *http.Transport
)

func safeWebhookDialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	cleanHost := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	if cleanHost == "" || cleanHost == "localhost" || strings.HasSuffix(cleanHost, ".localhost") || cleanHost == "metadata.google.internal" {
		return nil, fmt.Errorf("Webhook URL 不允许指向本机或内网元数据地址: %s", host)
	}
	ips, err := resolveAndCheckWebhookHost(ctx, cleanHost)
	if err != nil {
		return nil, err
	}
	dialer := &net.Dialer{
		Timeout:   5 * time.Second,
		KeepAlive: 30 * time.Second,
	}
	var lastErr error
	for _, ipAddr := range ips {
		conn, derr := dialer.DialContext(ctx, network, net.JoinHostPort(ipAddr.IP.String(), port))
		if derr == nil {
			return conn, nil
		}
		lastErr = derr
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, fmt.Errorf("Webhook 连接失败: %s", addr)
}

func getSafeWebhookTransport() *http.Transport {
	safeWebhookTransportOnce.Do(func() {
		if dt, ok := http.DefaultTransport.(*http.Transport); ok && dt != nil {
			t := dt.Clone()
			t.DialContext = safeWebhookDialContext
			safeWebhookTransport = t
			return
		}
		safeWebhookTransport = &http.Transport{
			Proxy:               http.ProxyFromEnvironment,
			DialContext:         safeWebhookDialContext,
			MaxIdleConns:        16,
			IdleConnTimeout:     30 * time.Second,
			TLSHandshakeTimeout: 5 * time.Second,
		}
	})
	return safeWebhookTransport
}

func (c *Client) webhookHTTPClient() *http.Client {
	base := c.client()
	clone := *base
	clone.CheckRedirect = func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	}
	if !c.allowLoopback {
		if base.Transport == nil {
			clone.Transport = getSafeWebhookTransport()
		} else if tr, ok := base.Transport.(*http.Transport); ok && tr != nil {
			trClone := tr.Clone()
			trClone.DialContext = safeWebhookDialContext
			clone.Transport = trClone
		}
	}
	return &clone
}

func checkProviderWebhookError(provider string, body []byte) error {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil
	}
	switch provider {
	case "feishu":
		var resp struct {
			Code          int    `json:"code"`
			Msg           string `json:"msg"`
			StatusCode    int    `json:"StatusCode"`
			StatusMessage string `json:"StatusMessage"`
		}
		if json.Unmarshal(trimmed, &resp) == nil {
			if resp.Code != 0 {
				return fmt.Errorf("Webhook (feishu) 返回错误 code=%d: %s", resp.Code, resp.Msg)
			}
			if resp.StatusCode != 0 {
				return fmt.Errorf("Webhook (feishu) 返回错误 StatusCode=%d: %s", resp.StatusCode, resp.StatusMessage)
			}
		}
	case "dingtalk", "wecom":
		var resp struct {
			ErrCode int    `json:"errcode"`
			ErrMsg  string `json:"errmsg"`
		}
		if json.Unmarshal(trimmed, &resp) == nil && resp.ErrCode != 0 {
			return fmt.Errorf("Webhook (%s) 返回错误 errcode=%d: %s", provider, resp.ErrCode, resp.ErrMsg)
		}
	}
	return nil
}

// SendWebhook posts a notification payload formatted for generic or mainstream webhook providers.
func (c *Client) SendWebhook(ctx context.Context, webhookURL, format, secret, title, messageHTML string) error {
	webhookURL = strings.TrimSpace(webhookURL)
	if webhookURL == "" {
		return fmt.Errorf("请先配置 Webhook URL")
	}
	if _, err := validateWebhookURL(ctx, webhookURL, c.allowLoopback); err != nil {
		return err
	}

	plain := PlainTextFromHTML(messageHTML)
	if strings.TrimSpace(title) == "" {
		if firstLine, _, _ := strings.Cut(plain, "\n"); firstLine != "" {
			title = firstLine
		} else {
			title = "AgyMate Alert"
		}
	}

	provider := DetectWebhookFormat(webhookURL, format)
	var payload any
	switch provider {
	case "discord":
		payload = map[string]any{"content": plain}
	case "slack":
		payload = map[string]any{"text": plain}
	case "feishu":
		payload = map[string]any{
			"msg_type": "text",
			"content":  map[string]string{"text": plain},
		}
	case "dingtalk", "wecom":
		payload = map[string]any{
			"msgtype": "text",
			"text":    map[string]string{"content": plain},
		}
	case "bark":
		payload = map[string]any{
			"title": title,
			"body":  plain,
			"group": "AgyMate",
		}
	default:
		payload = map[string]any{
			"event":     "agymate.alert",
			"title":     title,
			"text":      plain,
			"html":      messageHTML,
			"timestamp": time.Now().UTC().Format(time.RFC3339),
		}
	}

	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, webhookURL, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set("User-Agent", "AgyMate-Notifier/1.0")
	if sec := strings.TrimSpace(secret); sec != "" {
		mac := hmac.New(sha256.New, []byte(sec))
		_, _ = mac.Write(raw)
		req.Header.Set("X-AgyMate-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	}

	resp, err := c.webhookHTTPClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("Webhook (%s) 返回 HTTP %d: %s", provider, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	if err := checkProviderWebhookError(provider, body); err != nil {
		return err
	}
	return nil
}

// Dispatch delivers messageHTML to all enabled notification channels (Telegram and/or Webhook).
func (c *Client) Dispatch(ctx context.Context, cfg config.Config, title, messageHTML string) error {
	var errs []error
	if cfg.Telegram.Enabled && strings.TrimSpace(cfg.Telegram.BotToken) != "" && strings.TrimSpace(cfg.Telegram.ChatID) != "" {
		if err := c.SendHTML(ctx, cfg.Telegram.BotToken, cfg.Telegram.ChatID, messageHTML); err != nil {
			errs = append(errs, err)
		}
	}
	if cfg.Webhook.Enabled && strings.TrimSpace(cfg.Webhook.URL) != "" {
		if err := c.SendWebhook(ctx, cfg.Webhook.URL, cfg.Webhook.Format, cfg.Webhook.Secret, title, messageHTML); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
