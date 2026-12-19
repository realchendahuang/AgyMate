package main

import (
	"testing"

	"github.com/realchendahuang/AgyMate/internal/config"
	"github.com/realchendahuang/AgyMate/internal/instances"
)

func TestApplyConfigKeyValue(t *testing.T) {
	cfg := config.DefaultConfig()
	if err := applyConfigKeyValue(&cfg, "pricing.currency", "cny"); err != nil {
		t.Fatal(err)
	}
	if cfg.Pricing.Currency != "CNY" {
		t.Fatalf("expected CNY, got %q", cfg.Pricing.Currency)
	}
	if err := applyConfigKeyValue(&cfg, "webhook.enabled", "true"); err != nil {
		t.Fatal(err)
	}
	if err := applyConfigKeyValue(&cfg, "webhook.url", "https://hooks.slack.com/services/T/B/X"); err != nil {
		t.Fatal(err)
	}
	if !cfg.Webhook.Enabled || cfg.Webhook.URL == "" {
		t.Fatalf("expected webhook enabled, got %+v", cfg.Webhook)
	}
	if err := applyConfigKeyValue(&cfg, "unknown.key", "123"); err == nil {
		t.Fatal("expected error for unknown config key")
	}
	for _, tc := range []struct {
		key string
		val string
	}{
		{"pricing.currency", "EUR"},
		{"pricing.mode", "free"},
		{"cdp.hudPosition", "center"},
		{"language", "fr"},
		{"webhook.format", "xml"},
		{"pricing.usdToCny", "NaN"},
		{"colab.lowBalanceCCU", "Inf"},
		{"dock.maxIdlePerMount", "-1"},
	} {
		if err := applyConfigKeyValue(&cfg, tc.key, tc.val); err == nil {
			t.Fatalf("expected error for %s=%q", tc.key, tc.val)
		}
	}
	if err := applyConfigKeyValue(&cfg, "pollIntervalSec", "1"); err == nil {
		t.Fatal("expected error for pollIntervalSec=1")
	}
	if err := applyConfigKeyValue(&cfg, "pollIntervalSec", "999"); err == nil {
		t.Fatal("expected error for pollIntervalSec=999")
	}
	if err := applyConfigKeyValue(&cfg, "pollIntervalSec", "5"); err != nil {
		t.Fatal(err)
	}
	if cfg.PollIntervalSec != 5 {
		t.Fatalf("expected pollIntervalSec=5, got %d", cfg.PollIntervalSec)
	}
	if err := applyConfigKeyValue(&cfg, "pollIntervalSec", "120"); err != nil {
		t.Fatal(err)
	}
	if cfg.PollIntervalSec != 120 {
		t.Fatalf("expected pollIntervalSec=120, got %d", cfg.PollIntervalSec)
	}
	if err := applyConfigKeyValue(&cfg, "dock.parentRoots", "/a,/b"); err != nil {
		t.Fatal(err)
	}
	if len(cfg.Dock.ParentRoots) != 2 || cfg.Dock.ParentRoots[0] != "/a" || cfg.Dock.ParentRoots[1] != "/b" {
		t.Fatalf("unexpected CSV dock.parentRoots: %+v", cfg.Dock.ParentRoots)
	}
	if err := applyConfigKeyValue(&cfg, "dock.parentRoots", `["/c", "/d"]`); err != nil {
		t.Fatal(err)
	}
	if len(cfg.Dock.ParentRoots) != 2 || cfg.Dock.ParentRoots[0] != "/c" || cfg.Dock.ParentRoots[1] != "/d" {
		t.Fatalf("unexpected JSON dock.parentRoots: %+v", cfg.Dock.ParentRoots)
	}
	if err := applyConfigKeyValue(&cfg, "colab.monthlyAllowance", "2000"); err != nil {
		t.Fatal(err)
	}
	if cfg.Colab.MonthlyAllowance != 2000 {
		t.Fatalf("expected colab.monthlyAllowance=2000, got %v", cfg.Colab.MonthlyAllowance)
	}
	if err := applyConfigKeyValue(&cfg, "telegram.notifyOnError", "false"); err != nil {
		t.Fatal(err)
	}
	if cfg.Telegram.NotifyOnError {
		t.Fatal("expected telegram.notifyOnError=false")
	}
}

func TestRedactText(t *testing.T) {
	got := redactText("home=/Users/alice/.config email=alice.dev@example.com", "/Users/alice")
	want := "home=~/.config email=a***@example.com"
	if got != want {
		t.Fatalf("redactText() = %q, want %q", got, want)
	}
}

func TestSanitizeInstancesForJSON(t *testing.T) {
	in := []instances.Instance{
		{ID: "main", Hub: nil},
		{ID: "p1", Hub: &instances.HubInfo{PID: 123, HTTPPort: 4444, CSRFToken: "secret-csrf"}},
	}
	out := sanitizeInstancesForJSON(in)
	if len(out) != 2 {
		t.Fatalf("expected 2 instances, got %d", len(out))
	}
	if out[0].Hub != nil {
		t.Fatalf("expected nil Hub preserved, got %+v", out[0].Hub)
	}
	if out[1].Hub == nil || out[1].Hub.CSRFToken != "" || out[1].Hub.PID != 123 {
		t.Fatalf("expected CSRFToken cleared without dropping HubInfo, got %+v", out[1].Hub)
	}
	if in[1].Hub.CSRFToken != "secret-csrf" {
		t.Fatalf("expected input HubInfo not mutated, got %q", in[1].Hub.CSRFToken)
	}
}

func TestNormalizeWorkspaceBindingKey(t *testing.T) {
	if _, err := normalizeWorkspaceBindingKey("   "); err == nil {
		t.Fatal("expected error for empty workspace path")
	}
	got, err := normalizeWorkspaceBindingKey("/tmp/foo/../bar/")
	if err != nil {
		t.Fatal(err)
	}
	if got != "/tmp/bar" {
		t.Fatalf("normalizeWorkspaceBindingKey() = %q, want /tmp/bar", got)
	}
}
