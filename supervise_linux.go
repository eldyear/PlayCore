package main

import (
	"os/exec"
	"syscall"
)

// startChild: сторожа убили — рабочий процесс не должен остаться держать порт.
func startChild(cmd *exec.Cmd) error {
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	return cmd.Start()
}
