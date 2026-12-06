//go:build !darwin || !cgo

package gui

import (
	"errors"
	"testing"
)

func TestRunStubReturnsUnsupported(t *testing.T) {
	err := Run(Options{StartTray: true})
	if !errors.Is(err, ErrDesktopUnsupported) {
		t.Fatalf("Run() error = %v, want ErrDesktopUnsupported", err)
	}
}
