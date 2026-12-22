// Command agymate-desktop runs AgyMate as a standalone macOS desktop companion (Wails v3).
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	agymate "github.com/realchendahuang/AgyMate"
	"github.com/realchendahuang/AgyMate/internal/doctor"
	"github.com/realchendahuang/AgyMate/internal/gui"
)

func parseDesktopArgs(args []string, errOut io.Writer) (gui.Options, error) {
	// macOS LaunchServices may inject -psn_<high>_<low> when opening a .app bundle.
	filtered := make([]string, 0, len(args))
	for _, a := range args {
		if strings.HasPrefix(a, "-psn_") {
			continue
		}
		filtered = append(filtered, a)
	}

	fs := flag.NewFlagSet("agymate-desktop", flag.ContinueOnError)
	if errOut != nil {
		fs.SetOutput(errOut)
	}
	addr := fs.String("addr", "", "监听地址 (默认读取 config.json 的 127.0.0.1:3778)")
	tray := fs.Bool("tray", true, "仅在菜单栏常驻启动，不自动弹出主窗口")
	if err := fs.Parse(filtered); err != nil {
		return gui.Options{}, err
	}
	if fs.NArg() > 0 {
		return gui.Options{}, fmt.Errorf(
			"unexpected positional arguments %q: AgyMate.app is the desktop GUI companion and does not handle CLI subcommands; use the 'agymate' CLI binary instead",
			strings.Join(fs.Args(), " "),
		)
	}
	return gui.Options{
		ListenAddr: *addr,
		StartTray:  *tray,
	}, nil
}

func main() {
	doctor.SetEmbeddedPluginFS(agymate.AntigravityPluginFS())
	opts, err := parseDesktopArgs(os.Args[1:], os.Stderr)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			os.Exit(0)
		}
		fmt.Fprintf(os.Stderr, "agymate-desktop: %v\n", err)
		os.Exit(2)
	}

	if err := runDesktop(opts); err != nil {
		fmt.Fprintf(os.Stderr, "agymate-desktop: %v\n", err)
		os.Exit(1)
	}
}
