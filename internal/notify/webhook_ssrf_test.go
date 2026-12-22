package notify

import (
	"context"
	"net"
	"strings"
	"testing"
)

func TestIsBlockedWebhookIPCoverage(t *testing.T) {
	blocked := []string{
		"127.0.0.1",
		"::1",
		"10.0.0.1",
		"172.16.0.1",
		"192.168.1.10",
		"169.254.169.254",
		"100.64.0.1",
		"100.127.255.254",
		"224.0.0.1",
		"0.0.0.0",
		"::ffff:127.0.0.1",
		"::ffff:100.64.1.2",
	}
	for _, raw := range blocked {
		ip := net.ParseIP(raw)
		if ip == nil {
			t.Fatalf("failed to parse IP %q", raw)
		}
		if !isBlockedWebhookIP(ip) {
			t.Errorf("expected IP %s to be blocked", raw)
		}
	}
	allowed := []string{"1.1.1.1", "8.8.8.8", "100.63.255.255", "100.128.0.1", "2606:4700:4700::1111"}
	for _, raw := range allowed {
		ip := net.ParseIP(raw)
		if ip == nil {
			t.Fatalf("failed to parse IP %q", raw)
		}
		if isBlockedWebhookIP(ip) {
			t.Errorf("expected public IP %s to be allowed", raw)
		}
	}
}

func TestValidateWebhookURLFailClosedAndDialGuard(t *testing.T) {
	ctx := context.Background()
	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := validateWebhookURL(canceledCtx, "https://webhook.example.com/hook", false); err == nil {
		t.Fatal("expected DNS lookup error to fail closed when allowLoopback=false")
	}
	if _, err := validateWebhookURL(ctx, "http://100.64.10.20/hook", false); err == nil {
		t.Fatal("expected CGNAT IP to be rejected")
	}
	if _, err := safeWebhookDialContext(ctx, "tcp", "127.0.0.1:80"); err == nil || !strings.Contains(err.Error(), "不允许") {
		t.Fatalf("expected safeWebhookDialContext to block 127.0.0.1, got %v", err)
	}
	if _, err := safeWebhookDialContext(ctx, "tcp", "100.64.0.5:443"); err == nil {
		t.Fatal("expected safeWebhookDialContext to block CGNAT IP")
	}
	if _, err := safeWebhookDialContext(ctx, "tcp", "localhost:80"); err == nil {
		t.Fatal("expected safeWebhookDialContext to block localhost")
	}
}
