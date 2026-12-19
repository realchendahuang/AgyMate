package doctor

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/realchendahuang/AgyMate/internal/config"
	"github.com/realchendahuang/AgyMate/internal/instances"
)

func TestBuildAgentConfigCheckCleanAndIssues(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	gemCfg := filepath.Join(home, ".gemini", "config")
	skillGood := filepath.Join(gemCfg, "skills", "good-skill")
	skillBad := filepath.Join(gemCfg, "skills", "bad-skill")
	if err := os.MkdirAll(skillGood, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(skillBad, 0o755); err != nil {
		t.Fatal(err)
	}

	// Valid executable script
	binPath := filepath.Join(home, "bin-ok")
	if err := os.WriteFile(binPath, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	// Clean setup
	if err := os.WriteFile(filepath.Join(gemCfg, "mcp_config.json"),
		[]byte(`{"mcpServers":{"ok":{"command":"`+filepath.ToSlash(binPath)+`"},"remote":{"serverUrl":"https://example.com/mcp"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gemCfg, "hooks.json"),
		[]byte(`{"agymate":{"command":"`+filepath.ToSlash(binPath)+` hook"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillGood, "SKILL.md"),
		[]byte("---\nname: good-skill\ndescription: valid skill\n---\n# Body\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gemCfg, "GEMINI.md"), []byte("# Rules\nkeep it minimal\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := os.RemoveAll(skillBad); err != nil {
		t.Fatal(err)
	}
	clean := buildAgentConfigCheck(config.DefaultConfig(), nil)
	if clean.Status != "ok" {
		t.Fatalf("expected clean agent_config ok, got %+v", clean)
	}

	// Introduce issues (including a secret that must NOT appear in Detail)
	if err := os.MkdirAll(skillBad, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gemCfg, "mcp_config.json"),
		[]byte(`{"mcpServers":{"broken":{"command":"/nonexistent/mcp-bin","env":{"API_KEY":"SUPER_SECRET_123"}}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gemCfg, "settings.json"), []byte(`{bad json`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gemCfg, "hooks.json"),
		[]byte(`{"stop":{"command":"/nonexistent/hook-bin --token=SECRET_HOOK_456"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillBad, "SKILL.md"),
		[]byte("---\nname: bad-skill\n---\n# Missing desc\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gemCfg, "AGENTS.md"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	big := make([]byte, maxRuleFileBytes+1024)
	for i := range big {
		big[i] = 'a'
	}
	if err := os.WriteFile(filepath.Join(gemCfg, "GEMINI.md"), big, 0o644); err != nil {
		t.Fatal(err)
	}

	// Symlinked profile dir should be deduplicated and not double-reported.
	profHome := filepath.Join(home, "profile-home")
	if err := os.MkdirAll(profHome, 0o755); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Symlink(filepath.Join(home, ".gemini"), filepath.Join(profHome, ".gemini")); err != nil {
			t.Fatal(err)
		}
	}

	rep := buildAgentConfigCheck(config.DefaultConfig(), []instances.Instance{
		{ID: "p1", Kind: instances.KindProfile, HomeDir: profHome},
	})
	if rep.Status != "warn" {
		t.Fatalf("expected warn on broken agent configs, got %+v", rep)
	}
	for _, want := range []string{
		"mcp_config.json:broken",
		"settings.json: JSON 语法无效",
		"hooks.json:stop",
		"bad-skill/SKILL.md: frontmatter 缺少 description",
		"AGENTS.md: 文件为空",
		"GEMINI.md: 文件过大",
	} {
		if !strings.Contains(rep.Detail, want) {
			t.Fatalf("expected Detail to contain %q, got %q", want, rep.Detail)
		}
	}
	if strings.Contains(rep.Detail, "SUPER_SECRET_123") || strings.Contains(rep.Detail, "SECRET_HOOK_456") {
		t.Fatalf("agent_config check leaked secret in Detail: %q", rep.Detail)
	}
	if strings.Contains(rep.Detail, "profile:p1") {
		t.Fatalf("symlinked profile .gemini should be deduplicated, got %q", rep.Detail)
	}
}
