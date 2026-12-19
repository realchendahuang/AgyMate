package notify

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/realchendahuang/AgyMate/internal/config"
)

func TestDetectWebhookFormat(t *testing.T) {
	tests := []struct {
		url    string
		cfg    string
		expect string
	}{
		{"https://discord.com/api/webhooks/123/abc", "auto", "discord"},
		{"https://hooks.slack.com/services/T0/B0/XX", "auto", "slack"},
		{"https://open.feishu.cn/open-apis/bot/v2/hook/abc", "auto", "feishu"},
		{"https://oapi.dingtalk.com/robot/send?access_token=abc", "auto", "dingtalk"},
		{"https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=abc", "auto", "wecom"},
		{"https://api.day.app/device-key/", "auto", "bark"},
		{"https://example.com/hook", "auto", "generic"},
		{"https://example.com/hook", "feishu", "feishu"},
	}
	for _, tc := range tests {
		if got := DetectWebhookFormat(tc.url, tc.cfg); got != tc.expect {
			t.Errorf("DetectWebhookFormat(%q, %q) = %q, want %q", tc.url, tc.cfg, got, tc.expect)
		}
	}
}

func TestPlainTextFromHTML(t *testing.T) {
	in := "⚠️ <b>AgyMate · Alert</b>\nAccount: <code>a&lt;b@example.com</code>"
	got := PlainTextFromHTML(in)
	want := "⚠️ AgyMate · Alert\nAccount: a<b@example.com"
	if got != want {
		t.Fatalf("PlainTextFromHTML() = %q, want %q", got, want)
	}
}

func TestSendWebhookGenericWithHMACAndFeishu(t *testing.T) {
	var gotBody []byte
	var gotSig string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotBody, _ = io.ReadAll(r.Body)
		gotSig = r.Header.Get("X-AgyMate-Signature")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer ts.Close()

	cli := NewClient()
	cli.allowLoopback = true
	secret := "my-webhook-secret"
	err := cli.SendWebhook(context.Background(), ts.URL, "generic", secret, "AgyMate Test", "<b>Hello</b> <code>world</code>")
	if err != nil {
		t.Fatalf("SendWebhook generic failed: %v", err)
	}

	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(gotBody)
	wantSig := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	if gotSig != wantSig {
		t.Fatalf("expected signature %q, got %q", wantSig, gotSig)
	}

	var genericPayload map[string]any
	if err := json.Unmarshal(gotBody, &genericPayload); err != nil {
		t.Fatalf("unmarshal generic payload: %v", err)
	}
	if genericPayload["text"] != "Hello world" || genericPayload["event"] != "agymate.alert" {
		t.Fatalf("unexpected generic payload: %+v", genericPayload)
	}

	// Verify Feishu payload structure
	err = cli.SendWebhook(context.Background(), ts.URL, "feishu", "", "Title", "<b>Quota Low</b>")
	if err != nil {
		t.Fatalf("SendWebhook feishu failed: %v", err)
	}
	var feishuPayload struct {
		MsgType string            `json:"msg_type"`
		Content map[string]string `json:"content"`
	}
	if err := json.Unmarshal(gotBody, &feishuPayload); err != nil {
		t.Fatalf("unmarshal feishu payload: %v", err)
	}
	if feishuPayload.MsgType != "text" || feishuPayload.Content["text"] != "Quota Low" {
		t.Fatalf("unexpected feishu payload: %+v", feishuPayload)
	}
}

func TestDispatchWebhookOnly(t *testing.T) {
	called := false
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		body, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(body), "Quota Warning") {
			t.Errorf("unexpected webhook body: %s", string(body))
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer ts.Close()

	cfg := config.DefaultConfig()
	cfg.Webhook.Enabled = true
	cfg.Webhook.URL = ts.URL
	cfg.Webhook.Format = "slack"

	cli := NewClient()
	cli.allowLoopback = true
	if err := cli.Dispatch(context.Background(), cfg, "Quota", "<b>Quota Warning</b>"); err != nil {
		t.Fatalf("Dispatch failed: %v", err)
	}
	if !called {
		t.Fatal("expected webhook server to be invoked")
	}
}

func TestDetectWebhookFormatExactDomain(t *testing.T) {
	if got := DetectWebhookFormat("https://notdiscord.com/hook", "auto"); got != "generic" {
		t.Fatalf("expected generic for spoofed domain notdiscord.com, got %q", got)
	}
	if got := DetectWebhookFormat("https://discord.com.evil.test/hook", "auto"); got != "generic" {
		t.Fatalf("expected generic for spoofed domain discord.com.evil.test, got %q", got)
	}
	if got := DetectWebhookFormat("https://ptb.discord.com/api/webhooks/1/a", "auto"); got != "discord" {
		t.Fatalf("expected discord for subdomain ptb.discord.com, got %q", got)
	}
}

func TestSendWebhookBlocksSSRFAndRedirects(t *testing.T) {
	cli := NewClient()
	for _, badURL := range []string{
		"http://127.0.0.1:3778/api/overview",
		"http://localhost:8080/hook",
		"http://169.254.169.254/latest/meta-data/",
		"http://10.0.0.1/internal",
		"http://192.168.1.10/hook",
		"http://[::1]:8080/hook",
		"http://metadata.google.internal/computeMetadata/v1/",
	} {
		if err := cli.SendWebhook(context.Background(), badURL, "generic", "", "t", "hi"); err == nil {
			t.Errorf("expected SSRF block for %q, got nil error", badURL)
		}
	}

	redirTargetHit := false
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		redirTargetHit = true
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()

	redir := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	defer redir.Close()

	testCli := NewClient()
	testCli.allowLoopback = true
	if err := testCli.SendWebhook(context.Background(), redir.URL, "generic", "", "t", "hi"); err == nil {
		t.Fatal("expected redirect response to be rejected without following")
	}
	if redirTargetHit {
		t.Fatal("webhook client followed redirect blindly")
	}
}

func TestSendWebhookDetectsProviderHTTPError(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		if r.URL.Path == "/feishu" {
			_, _ = w.Write([]byte(`{"code":19024,"msg":"Key Words Not Found"}`))
			return
		}
		_, _ = w.Write([]byte(`{"errcode":310000,"errmsg":"sign not match"}`))
	}))
	defer ts.Close()

	cli := NewClient()
	cli.allowLoopback = true
	if err := cli.SendWebhook(context.Background(), ts.URL+"/feishu", "feishu", "", "t", "hi"); err == nil || !strings.Contains(err.Error(), "19024") {
		t.Fatalf("expected feishu code error, got %v", err)
	}
	if err := cli.SendWebhook(context.Background(), ts.URL+"/dingtalk", "dingtalk", "", "t", "hi"); err == nil || !strings.Contains(err.Error(), "310000") {
		t.Fatalf("expected dingtalk errcode error, got %v", err)
	}
}
