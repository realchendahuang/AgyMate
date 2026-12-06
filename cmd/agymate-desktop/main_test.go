package main

import (
	"bytes"
	"testing"
)

func TestParseDesktopArgsAcceptsValidFlags(t *testing.T) {
	opts, err := parseDesktopArgs(nil, &bytes.Buffer{})
	if err != nil {
		t.Fatalf("unexpected error for empty args: %v", err)
	}
	if !opts.StartTray || opts.ListenAddr != "" {
		t.Fatalf("unexpected default opts: %+v", opts)
	}

	opts, err = parseDesktopArgs([]string{"-psn_0_123456", "--tray=false", "--addr=127.0.0.1:3999"}, &bytes.Buffer{})
	if err != nil {
		t.Fatalf("unexpected error for valid desktop flags: %v", err)
	}
	if opts.StartTray || opts.ListenAddr != "127.0.0.1:3999" {
		t.Fatalf("unexpected parsed opts: %+v", opts)
	}
}

func TestParseDesktopArgsRejectsCLISubcommands(t *testing.T) {
	cases := [][]string{
		{"hook", "--event", "PostToolUse"},
		{"sidecar-proxy"},
		{"mcp"},
		{"serve"},
		{"doctor"},
		{"--unknown-flag"},
	}
	for _, args := range cases {
		var stderr bytes.Buffer
		if _, err := parseDesktopArgs(args, &stderr); err == nil {
			t.Errorf("expected parseDesktopArgs(%v) to fail and refuse GUI launch", args)
		}
	}
}
