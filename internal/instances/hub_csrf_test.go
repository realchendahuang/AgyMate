package instances

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadAliveHubCandidates_PreservesCSRFTokenAndOmitsFromJSON(t *testing.T) {
	dir := t.TempDir()
	raw := `{"pid":4242,"httpPort":18080,"httpsPort":18443,"lsVersion":"2.43.1","csrfToken":"secret-csrf-token"}`
	if err := os.WriteFile(filepath.Join(dir, "hub_4242.json"), []byte(raw), 0o600); err != nil {
		t.Fatalf("write hub file: %v", err)
	}

	cands := readAliveHubCandidates(dir, []procEntry{{PID: 4242}})
	if len(cands) != 1 {
		t.Fatalf("expected 1 hub candidate, got %d", len(cands))
	}
	hub := cands[0].hub
	if hub.CSRFToken != "secret-csrf-token" {
		t.Fatalf("expected CSRFToken %q, got %q", "secret-csrf-token", hub.CSRFToken)
	}

	out, err := json.Marshal(hub)
	if err != nil {
		t.Fatalf("marshal HubInfo: %v", err)
	}
	if strings.Contains(string(out), "secret-csrf-token") || strings.Contains(string(out), "csrfToken") {
		t.Fatalf("HubInfo JSON should omit CSRFToken, got: %s", string(out))
	}
}
