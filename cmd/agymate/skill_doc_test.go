package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var skillCLILineRe = regexp.MustCompile(`(?:^|\s)(?:~/.local/bin/)?agymate\s+([^\n#` + "`" + `|;&]+)`)

// TestSkillDocCLICommandsMatchCobra verifies that every `agymate <subcommand>` and `--flag`
// documented in antigravity-plugin/skills/agymate/SKILL.md resolves against the real Cobra tree.
func TestSkillDocCLICommandsMatchCobra(t *testing.T) {
	skillPath := filepath.Join("..", "..", "antigravity-plugin", "skills", "agymate", "SKILL.md")
	raw, err := os.ReadFile(skillPath)
	if err != nil {
		t.Fatalf("read %s: %v", skillPath, err)
	}

	root := buildRootCmd()
	inCodeFence := false
	checked := 0

	for lineNo, rawLine := range strings.Split(string(raw), "\n") {
		trimmed := strings.TrimSpace(rawLine)
		if strings.HasPrefix(trimmed, "```") {
			inCodeFence = !inCodeFence
			continue
		}
		if !inCodeFence || trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if !strings.HasPrefix(trimmed, "~/.local/bin/agymate ") && !strings.HasPrefix(trimmed, "agymate ") {
			continue
		}
		// Strip trailing inline shell comments
		if idx := strings.Index(trimmed, " #"); idx > 0 {
			trimmed = strings.TrimSpace(trimmed[:idx])
		}
		m := skillCLILineRe.FindStringSubmatch(trimmed)
		if len(m) < 2 {
			continue
		}
		tokens := splitSimpleShellTokens(m[1])
		if len(tokens) == 0 {
			continue
		}
		// Separate leading non-flag tokens (subcommand path + positional placeholders)
		var subTokens []string
		var flags []string
		for _, tok := range tokens {
			if strings.HasPrefix(tok, "--") {
				flagName := strings.TrimPrefix(tok, "--")
				if eq := strings.IndexByte(flagName, '='); eq >= 0 {
					flagName = flagName[:eq]
				}
				if flagName != "" {
					flags = append(flags, flagName)
				}
				continue
			}
			if len(flags) == 0 && !strings.HasPrefix(tok, "<") && !strings.HasPrefix(tok, "[") && !strings.HasPrefix(tok, "/") && !strings.Contains(tok, "@") && !strings.HasPrefix(tok, "\"") {
				subTokens = append(subTokens, tok)
			}
		}
		if len(subTokens) == 0 {
			continue
		}

		// Resolve subcommand path (up to 2 levels: e.g. `dock run`, `profile sync`, `service status`)
		cmd, rest, ferr := root.Find(subTokens)
		if ferr != nil || cmd == nil || cmd == root {
			t.Errorf("SKILL.md:%d: command %q does not resolve to a valid subcommand (err=%v, rest=%v)", lineNo+1, trimmed, ferr, rest)
			continue
		}
		// For parent group commands (like `dock`, `profile`, `config`, `service`, `cache`),
		// ensure the second token (when non-placeholder and non-positional) actually resolved.
		if len(subTokens) >= 2 && cmd.HasSubCommands() && cmd.Use != "colab" && cmd.Use != "perks" && cmd.Use != "dock" {
			t.Errorf("SKILL.md:%d: command %q stopped at group %q with unresolved subcommand %v", lineNo+1, trimmed, cmd.CommandPath(), rest)
			continue
		}
		if cmd.Use == "dock" && len(subTokens) >= 2 && len(rest) > 0 {
			t.Errorf("SKILL.md:%d: unknown dock subcommand %q in %q", lineNo+1, rest[0], trimmed)
			continue
		}

		for _, fl := range flags {
			if cmd.Flags().Lookup(fl) == nil && cmd.InheritedFlags().Lookup(fl) == nil {
				t.Errorf("SKILL.md:%d: command %q has no flag --%s (line: %s)", lineNo+1, cmd.CommandPath(), fl, trimmed)
			}
		}
		checked++
	}

	if checked < 25 {
		t.Fatalf("expected to validate at least 25 CLI commands in SKILL.md, only checked %d", checked)
	}
}

func splitSimpleShellTokens(s string) []string {
	var out []string
	var cur strings.Builder
	var quote byte
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if quote != 0 {
			if ch == quote {
				quote = 0
			} else {
				cur.WriteByte(ch)
			}
			continue
		}
		if ch == '"' || ch == '\'' {
			quote = ch
			continue
		}
		if ch == ' ' || ch == '\t' {
			if cur.Len() > 0 {
				out = append(out, cur.String())
				cur.Reset()
			}
			continue
		}
		cur.WriteByte(ch)
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}
