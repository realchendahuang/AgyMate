//go:build windows

package colab

import "os/exec"

func configureTunnelProc(cmd *exec.Cmd) {
	// On Windows, CommandContext terminates cmd.Process directly.
	_ = cmd
}
