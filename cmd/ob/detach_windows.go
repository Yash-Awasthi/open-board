//go:build windows

package main

import (
	"os/exec"
	"syscall"
)

const (
	detachedProcess        = 0x00000008
	createNewProcessGroup  = 0x00000200
	createBreakawayFromJob = 0x01000000
	createNoWindow         = 0x08000000
)

// detach makes a child outlive the shell that ran `ob up`; breakaway lets it
// leave an agent's job object, which would otherwise kill it on exit.
func detach(cmd *exec.Cmd, breakaway bool) {
	flags := uint32(detachedProcess | createNewProcessGroup | createNoWindow)
	if breakaway {
		flags |= createBreakawayFromJob
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: flags, HideWindow: true}
}
