//go:build windows

package agent

import (
	"os/exec"
	"syscall"
)

// hideWindow keeps the helper from opening a console window when the agent runs in the background.
func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
}
