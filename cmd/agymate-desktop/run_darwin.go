//go:build darwin && cgo

package main

import "github.com/realchendahuang/AgyMate/internal/gui"

func runDesktop(opts gui.Options) error {
	return gui.Run(opts)
}
