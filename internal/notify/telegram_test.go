package notify

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestFormatNotificationsChineseAndUTF8SafeTruncation(t *testing.T) {
	longErr := strings.Repeat("模型返回异常中文提示信息", 30)
	stopMsg := FormatSessionStop("main", "构建并测试后端", "AgyMate", "Gemini 4 Carbon", "EXCEEDED_MAX_STEPS", longErr, 125, true)
	if !utf8.ValidString(stopMsg) {
		t.Fatal("FormatSessionStop produced invalid UTF-8 after truncation")
	}
	for _, want := range []string{"任务异常中断", "2 分 05 秒", "达到最大执行步数上限"} {
		if !strings.Contains(stopMsg, want) {
			t.Fatalf("expected stopMsg to contain %q, got:\n%s", want, stopMsg)
		}
	}

	waitMsg := FormatWaitingAlert("p1", "", "demo", 75)
	if !strings.Contains(waitMsg, "未命名会话") || !strings.Contains(waitMsg, "1 分 15 秒") {
		t.Fatalf("unexpected waitMsg:\n%s", waitMsg)
	}

	quotaMsg := FormatLowQuotaAlert("dev@example.com", "Gemini · 5小时限额", "5h", 9.5, "2030-01-01T00:00:00Z")
	if !strings.Contains(quotaMsg, "配额低水位预警") || !strings.Contains(quotaMsg, "Gemini · 5小时限额") {
		t.Fatalf("unexpected quotaMsg:\n%s", quotaMsg)
	}

	refillEN := FormatQuotaRefillAlert("dev@example.com", "Claude / GPT", "weekly", 100, "2030-01-08T00:00:00Z", "en")
	if !strings.Contains(refillEN, "Quota Refilled") || !strings.Contains(refillEN, "100%") || !strings.Contains(refillEN, "Weekly") {
		t.Fatalf("unexpected refillEN:\n%s", refillEN)
	}
	refillZH := FormatQuotaRefillAlert("dev@example.com", "Claude / GPT", "weekly", 100, "2030-01-08T00:00:00Z", "zh")
	if !strings.Contains(refillZH, "配额已恢复可用") || !strings.Contains(refillZH, "100%") || !strings.Contains(refillZH, "周配额") {
		t.Fatalf("unexpected refillZH:\n%s", refillZH)
	}
}

func TestSendHTMLRedactsBotTokenInErrors(t *testing.T) {
	cli := NewClient()
	cli.baseURL = "http://127.0.0.1:1"
	secret := "123456789:ABCDEFGH_super_secret_token"
	err := cli.SendHTML(context.Background(), secret, "42", "<b>test</b>")
	if err == nil {
		t.Fatal("expected transport error against unreachable port")
	}
	if strings.Contains(err.Error(), secret) {
		t.Fatalf("SendHTML leaked botToken in error: %s", err.Error())
	}
	if !strings.Contains(err.Error(), "[REDACTED]") {
		t.Fatalf("expected [REDACTED] placeholder in error: %s", err.Error())
	}
}
