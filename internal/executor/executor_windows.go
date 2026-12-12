//go:build windows

package executor

import "os/exec"

func configureProcessGroup(cmd *exec.Cmd) {
	// Windows process group termination is handled by exec.CommandContext.
}
