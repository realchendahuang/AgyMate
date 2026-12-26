package config

import "testing"

func TestValidateListenAddr(t *testing.T) {
	valid := []string{
		"127.0.0.1:3778",
		"localhost:3778",
		"[::1]:3778",
		"127.0.0.1:1",
		"127.0.0.1:65535",
	}
	for _, addr := range valid {
		if err := ValidateListenAddr(addr); err != nil {
			t.Fatalf("expected valid %q: %v", addr, err)
		}
	}
	invalid := []string{
		"",
		":3778",
		"0.0.0.0:3778",
		"[::]:3778",
		"192.168.1.10:3778",
		"example.com:3778",
		"127.0.0.1",
		"127.0.0.1:0",
		"127.0.0.1:70000",
	}
	for _, addr := range invalid {
		if err := ValidateListenAddr(addr); err == nil {
			t.Fatalf("expected invalid %q", addr)
		}
	}
}
