//go:build !darwin || !cgo

package main

import "github.com/realchendahuang/AgyMate/internal/gui"

func runDesktop(_ gui.Options) error {
	return gui.ErrDesktopUnsupported
}
