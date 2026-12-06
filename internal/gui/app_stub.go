//go:build !darwin || !cgo

package gui

// Run returns ErrDesktopUnsupported on non-macOS or CGO-disabled builds so cross-platform
// tooling (`go vet ./...`, Linux CI, `CGO_ENABLED=0` builds) compiles cleanly without Wails CGO deps.
func Run(_ Options) error {
	return ErrDesktopUnsupported
}
